package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

const maxSubscriberDeliveryAttempts = 3

type subscriberStore struct {
	path string
	mu   sync.RWMutex
	ids  map[int64]struct{}
}

func newSubscriberStore(path string) (*subscriberStore, bool, error) {
	if path == "" {
		return nil, false, fmt.Errorf("subscriber file path is empty")
	}

	store := &subscriberStore{
		path: path,
		ids:  make(map[int64]struct{}),
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read subscriber file: %w", err)
	}

	var ids []int64
	if err := json.Unmarshal(data, &ids); err != nil {
		return nil, true, fmt.Errorf("decode subscriber file: %w", err)
	}
	for _, id := range ids {
		if id == 0 {
			return nil, true, fmt.Errorf("subscriber file contains an invalid chat ID")
		}
		store.ids[id] = struct{}{}
	}
	return store, true, nil
}

func (s *subscriberStore) add(id int64) (bool, error) {
	if id == 0 {
		return false, fmt.Errorf("chat ID must not be zero")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.ids[id]; exists {
		return false, nil
	}
	s.ids[id] = struct{}{}
	if err := s.saveLocked(); err != nil {
		delete(s.ids, id)
		return false, err
	}
	return true, nil
}

func (s *subscriberStore) remove(id int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.ids[id]; !exists {
		return false, nil
	}
	delete(s.ids, id)
	if err := s.saveLocked(); err != nil {
		s.ids[id] = struct{}{}
		return false, err
	}
	return true, nil
}

func (s *subscriberStore) list() []int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := make([]int64, 0, len(s.ids))
	for id := range s.ids {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (s *subscriberStore) saveLocked() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create subscriber directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".subscribers-*.json")
	if err != nil {
		return fmt.Errorf("create temporary subscriber file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return fmt.Errorf("set subscriber file permissions: %w", err)
	}
	if err := json.NewEncoder(tmp).Encode(s.listLocked()); err != nil {
		tmp.Close()
		return fmt.Errorf("encode subscribers: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync subscribers: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close subscriber file: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("replace subscriber file: %w", err)
	}
	return nil
}

func (s *subscriberStore) listLocked() []int64 {
	ids := make([]int64, 0, len(s.ids))
	for id := range s.ids {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

type subscriberNotifier struct {
	subscribers *subscriberStore
	sendToChat  func(int64, string) error
	pending     map[string]*notificationDelivery
}

type notificationDelivery struct {
	delivered map[int64]struct{}
	attempts  map[int64]int
}

func newSubscriberNotifier(subscribers *subscriberStore, send func(int64, string) error) *subscriberNotifier {
	return &subscriberNotifier{
		subscribers: subscribers,
		sendToChat:  send,
		pending:     make(map[string]*notificationDelivery),
	}
}

func (n *subscriberNotifier) send(message string) error {
	ids := n.subscribers.list()
	if len(ids) == 0 {
		log.Printf("Power notification skipped: there are no subscribers")
		delete(n.pending, message)
		return nil
	}

	delivery := n.pending[message]
	if delivery == nil {
		delivery = &notificationDelivery{
			delivered: make(map[int64]struct{}),
			attempts:  make(map[int64]int),
		}
	}

	var failures []error
	for _, id := range ids {
		if _, ok := delivery.delivered[id]; ok || delivery.attempts[id] >= maxSubscriberDeliveryAttempts {
			continue
		}
		if err := n.sendToChat(id, message); err != nil {
			delivery.attempts[id]++
			log.Printf("Could not send power notification to a subscriber: %v", err)
			if delivery.attempts[id] < maxSubscriberDeliveryAttempts {
				failures = append(failures, fmt.Errorf("notification delivery failed: %w", err))
			}
			continue
		}
		delivery.delivered[id] = struct{}{}
	}

	allDone := true
	for _, id := range ids {
		if _, ok := delivery.delivered[id]; !ok && delivery.attempts[id] < maxSubscriberDeliveryAttempts {
			allDone = false
			break
		}
	}
	if allDone {
		delete(n.pending, message)
		return nil
	}
	n.pending[message] = delivery
	return errors.Join(failures...)
}
