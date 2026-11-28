# 🤖 kbot

Telegram bot written in Go.

**Bot:** https://t.me/goncharenkooleksii_bot

---

## 🚀 Installation

Clone the repository:

```bash
git clone https://github.com/ogoncharenko32/kbot.git
cd kbot
```

---

## ▶️ Usage

Start the bot:

```bash
make build
make run
```

Set up your Telegram Bot Token:

```bash
TELE_TOKEN:
# Paste your token (Ctrl+Shift+V or Ctrl+V depending on your terminal)
```

---

## 💬 Available Commands

| Command | Description |
|---------|-------------|
| `/start hello` | Returns a welcome message and the current bot version. |
| `/start time` | Returns a current time. |
| `/start date` | Returns a current date. |
| `/chatid` | Shows the current chat ID for configuring notifications. |
| `/light` | Checks whether the configured device responds to ICMP; this is only an indication of power/network availability. |
| `/stop` | Unsubscribes the current private chat from power notifications. |

## ⚡ Power monitoring

Each private chat that sends `/start` is subscribed to power notifications.
The subscriber list is stored in `/data/subscribers.json`; `/stop` removes the
current chat from it. In Kubernetes, `kubernetes/kbot.yaml` mounts a persistent
volume for this file. `TELE_CHAT_ID` is only used once to import the existing
single-chat configuration when the subscriber file does not exist.

Kbot checks `192.168.1.189` every 10 seconds by default. After three
consecutive failed ICMP checks, it sends one alert to all subscribers; when the
device responds again, it sends a recovery message. Set `POWER_PROBE_TARGET`
to monitor a different IP address.

To configure notifications, start kbot, send `/chatid` in the Telegram chat,
then restart it with that ID:

```bash
TELE_CHAT_ID=<chat-id> ./kbot start
```

For Docker, pass `-e TELE_CHAT_ID=<chat-id>` and optionally
`-e POWER_PROBE_TARGET=<ip-address>`. The Makefile's `run` target prompts for
both values. ICMP checks need either unprivileged ping sockets enabled by the
host's `net.ipv4.ping_group_range` or the `CAP_NET_RAW` capability.

The kbot host must remain powered and have Internet access during the outage
to deliver a Telegram alert. A target becoming unreachable can also indicate
a network issue, not just power loss.

## ☸️ Kubernetes

`kubernetes/kbot.yaml` deploys kbot into its own `kbot` namespace and creates
the persistent subscriber volume. Before applying it, create the
`kbot-credentials` Secret with a `TELE_TOKEN` key. Users must start the bot in
a private chat before it can send them notifications.

The init container clones `main` from this public repository and builds kbot
inside the cluster. After publishing changes to `main`, run
`kubectl rollout restart deployment/kbot -n kbot` to trigger a fresh build and
deployment. The build requires outbound access to GitHub and the Go module
proxy; Telegram credentials are only mounted into the bot container.

---

## 📦 Repository

https://github.com/ogoncharenko32/kbot