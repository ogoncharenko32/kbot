/*
Copyright © 2026 NAME HERE <EMAIL ADDRESS>
*/
package cmd

import (
	"context"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	telebot "gopkg.in/telebot.v4"
)

var (
	// TeleToken bot
	TeleToken = os.Getenv("TELE_TOKEN")
)

// kbotCmd represents the kbot command
var kbotCmd = &cobra.Command{
	Use:     "kbot",
	Aliases: []string{"start"},
	Short:   "A brief description of your command",
	Long: `A longer description that spans multiple lines and likely contains examples
and usage of using your command. For example:

Cobra is a CLI library for Go that empowers applications.
This application is a tool to generate the needed files
to quickly create a Cobra application.`,
	Run: func(cmd *cobra.Command, args []string) {

		fmt.Printf("kbot %s called", appVersion)

		kbot, err := telebot.NewBot(telebot.Settings{
			URL:    "",
			Token:  TeleToken,
			Poller: &telebot.LongPoller{Timeout: 10 * time.Second},
		})

		if err != nil {
			log.Fatalf("Please check TELE_TOKEN env variable. %s", err)
			return
		}

		subscribersPath := os.Getenv("SUBSCRIBERS_FILE")
		if subscribersPath == "" {
			subscribersPath = "subscribers.json"
		}
		subscribers, subscribersFileExists, err := newSubscriberStore(subscribersPath)
		if err != nil {
			log.Fatalf("Could not load subscribers: %v", err)
		}

		if chatIDValue := os.Getenv("TELE_CHAT_ID"); chatIDValue != "" && !subscribersFileExists {
			chatID, err := strconv.ParseInt(chatIDValue, 10, 64)
			if err != nil || chatID == 0 {
				log.Fatalf("Please check TELE_CHAT_ID env variable: must be a non-zero integer")
			}
			if _, err := subscribers.add(chatID); err != nil {
				log.Fatalf("Could not add the configured Telegram chat: %v", err)
			}
		}

		notifier := newSubscriberNotifier(subscribers, func(chatID int64, message string) error {
			_, err := kbot.Send(telebot.ChatID(chatID), message)
			return err
		})
		target := powerProbeTarget()
		log.Printf("Power monitoring enabled: Bluetti metrics primary, ICMP fallback to %s", target)
		history, err := loadPowerHistory(os.Getenv("POWER_HISTORY_FILE"))
		if err != nil {
			log.Fatalf("Could not load power history: %v", err)
		}
		schedule, err := loadScheduleStore(os.Getenv("SCHEDULE_FILE"))
		if err != nil {
			log.Fatalf("Could not load outage schedule: %v", err)
		}
		if addr := os.Getenv("POWER_HISTORY_ADDR"); addr != "" {
			go servePowerHistory(addr, history, schedule)
		}
		haClient := newHAClientFromEnv()
		if haClient != nil {
			log.Printf("Outage schedule sync enabled (%s)", haClient.entity)
			go runScheduleSync(context.Background(), haClient, schedule, scheduleSyncInterval, notifier.send)
		} else {
			log.Printf("Outage schedule sync disabled: HA_URL or HA_TOKEN is not set")
		}
		go runPowerMonitor(
			context.Background(),
			target,
			defaultProbeInterval,
			defaultProbeTimeout,
			defaultFailureThreshold,
			func(ctx context.Context) (bool, bool, error) {
				return readBluettiGridAvailability(
					ctx,
					powerMetricsURL(),
					bluettiMetricsHTTPClient,
					time.Now(),
				)
			},
			probeICMP,
			notifier.send,
			history.record,
		)

		start := func(m telebot.Context) error { return handleStart(m, subscribers) }
		stop := func(m telebot.Context) error { return handleStop(m, subscribers) }
		graph := func(m telebot.Context) error { return sendPowerGraph(m, history, schedule) }

		kbot.Handle("/start", start)
		kbot.Handle("/stop", stop)
		kbot.Handle("/chatid", sendChatID)
		kbot.Handle("/light", checkLight)
		kbot.Handle("/graph", graph)
		kbot.Handle("/menu", showMenu)
		scheduleHandler := func(m telebot.Context) error { return sendSchedule(m, schedule, haClient != nil) }
		kbot.Handle("/schedule", scheduleHandler)
		kbot.Handle(&btnSchedule, scheduleHandler)
		kbot.Handle(&btnLight, checkLight)
		kbot.Handle(&btnGraph, graph)
		kbot.Handle(&btnSubscribe, start)
		kbot.Handle(&btnStop, stop)
		kbot.Handle(&btnChatID, sendChatID)
		if err := kbot.SetCommands(botCommands()); err != nil {
			log.Printf("Could not set bot commands: %v", err)
		}

		kbot.Start()
	},
}

func sendChatID(m telebot.Context) error {
	chat := m.Chat()
	if chat == nil {
		return fmt.Errorf("cannot determine chat ID")
	}
	return m.Send(fmt.Sprintf("Chat ID: %d", chat.ID))
}

func checkLight(m telebot.Context) error {
	assessment, err := currentPowerAssessment(context.Background(), powerProbeTarget(), defaultProbeTimeout)
	if err != nil {
		log.Printf("Light check failed: %v", err)
		return m.Send(fmt.Sprintf("Не вдалося перевірити електропостачання: %v", err))
	}
	return m.Send(powerStatusMessage(assessment.up, assessment.source))
}

func lightStatusMessage(reachable bool) string {
	if reachable {
		return "✅ Тестовий пристрій доступний. Ймовірно, електропостачання є."
	}
	return "⚠️ Тестовий пристрій недоступний. Можлива відсутність електропостачання або проблема з мережею."
}

func powerProbeTarget() string {
	if target := os.Getenv("POWER_PROBE_TARGET"); target != "" {
		return target
	}
	return defaultPowerProbeTarget
}

func handleStart(m telebot.Context, subscribers *subscriberStore) error {
	chat := m.Chat()
	if chat == nil {
		return fmt.Errorf("cannot determine chat")
	}
	if chat.Type != telebot.ChatPrivate {
		return m.Send("Надішліть /start у приватному чаті з ботом, щоб підписатися.", mainMenu)
	}

	added, err := subscribers.add(chat.ID)
	if err != nil {
		log.Printf("Could not save Telegram subscriber: %v", err)
		return m.Send("Не вдалося зберегти підписку. Спробуйте пізніше.", mainMenu)
	}

	subscription := "Ви підписані на сповіщення про стан тестового пристрою. Відписатися: /stop."
	if !added {
		subscription = "Ви вже підписані на сповіщення. Відписатися: /stop."
	}

	switch m.Message().Payload {
	case "hello":
		return m.Send(fmt.Sprintf("Hello I`m Kbot %s!\n%s", appVersion, subscription), mainMenu)
	case "time":
		return m.Send(fmt.Sprintf("Current time is %s.\n%s", time.Now().Format(time.TimeOnly), subscription), mainMenu)
	case "date":
		return m.Send(fmt.Sprintf("Current date is %s.\n%s", time.Now().Format(time.DateOnly), subscription), mainMenu)
	case "chatid":
		return m.Send(fmt.Sprintf("Chat ID: %d\n%s", chat.ID, subscription), mainMenu)
	default:
		return m.Send(subscription, mainMenu)
	}
}

func handleStop(m telebot.Context, subscribers *subscriberStore) error {
	chat := m.Chat()
	if chat == nil {
		return fmt.Errorf("cannot determine chat")
	}
	if chat.Type != telebot.ChatPrivate {
		return m.Send("Відписатися можна командою /stop у приватному чаті з ботом.")
	}

	removed, err := subscribers.remove(chat.ID)
	if err != nil {
		log.Printf("Could not remove Telegram subscriber: %v", err)
		return m.Send("Не вдалося зберегти відписку. Спробуйте пізніше.")
	}
	if !removed {
		return m.Send("Ви не були підписані на сповіщення.")
	}
	return m.Send("Ви відписалися від сповіщень.")
}

func init() {
	rootCmd.AddCommand(kbotCmd)

	// Here you will define your flags and configuration settings.

	// Cobra supports Persistent Flags which will work for this command
	// and all subcommands, e.g.:
	// kbotCmd.PersistentFlags().String("foo", "", "A help for foo")

	// Cobra supports local flags which will only run when this command
	// is called directly, e.g.:
	// kbotCmd.Flags().BoolP("toggle", "t", false, "Help message for toggle")
}
