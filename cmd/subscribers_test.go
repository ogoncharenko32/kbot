package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSubscriberStorePersistsSubscriptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "subscribers.json")
	store, exists, err := newSubscriberStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("new subscriber file unexpectedly exists")
	}

	added, err := store.add(12345)
	if err != nil || !added {
		t.Fatalf("add subscriber: added=%t err=%v", added, err)
	}
	added, err = store.add(12345)
	if err != nil || added {
		t.Fatalf("duplicate subscription: added=%t err=%v", added, err)
	}
	if got, want := store.list(), []int64{12345}; !reflect.DeepEqual(got, want) {
		t.Fatalf("subscribers = %v, want %v", got, want)
	}

	reloaded, exists, err := newSubscriberStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("persisted subscriber file was not detected")
	}
	if got, want := reloaded.list(), []int64{12345}; !reflect.DeepEqual(got, want) {
		t.Fatalf("reloaded subscribers = %v, want %v", got, want)
	}

	removed, err := reloaded.remove(12345)
	if err != nil || !removed {
		t.Fatalf("remove subscriber: removed=%t err=%v", removed, err)
	}
	reloaded, _, err = newSubscriberStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.list(); len(got) != 0 {
		t.Fatalf("subscriber remained after persisted removal: %v", got)
	}
}

func TestSubscriberStoreRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subscribers.json")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := newSubscriberStore(path); err == nil {
		t.Fatal("expected corrupt subscriber file to fail")
	}
}

func TestSubscriberNotifierSendsToEverySubscriber(t *testing.T) {
	store, _, err := newSubscriberStore(filepath.Join(t.TempDir(), "subscribers.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{22, 11} {
		if _, err := store.add(id); err != nil {
			t.Fatal(err)
		}
	}

	var received []int64
	notifier := newSubscriberNotifier(store, func(id int64, _ string) error {
		received = append(received, id)
		return nil
	})
	if err := notifier.send("test alert"); err != nil {
		t.Fatal(err)
	}
	if got, want := received, []int64{11, 22}; !reflect.DeepEqual(got, want) {
		t.Fatalf("notification recipients = %v, want %v", got, want)
	}
}

func TestSubscriberNotifierRetriesOnlyFailedRecipients(t *testing.T) {
	store, _, err := newSubscriberStore(filepath.Join(t.TempDir(), "subscribers.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{11, 22} {
		if _, err := store.add(id); err != nil {
			t.Fatal(err)
		}
	}

	attempts := make(map[int64]int)
	notifier := newSubscriberNotifier(store, func(id int64, _ string) error {
		attempts[id]++
		if id == 22 && attempts[id] == 1 {
			return errors.New("temporary send error")
		}
		return nil
	})
	if err := notifier.send("test alert"); err == nil {
		t.Fatal("expected transient delivery error")
	}
	if err := notifier.send("test alert"); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	if attempts[11] != 1 || attempts[22] != 2 {
		t.Fatalf("send attempts = %v, wanted subscriber 11 once and subscriber 22 twice", attempts)
	}
}
