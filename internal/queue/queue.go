package queue

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

type QueueLease struct {
	ID        string
	Key       string
	HolderID  string
	ExpiresAt time.Time
}

type Queue struct {
	mu            sync.Mutex
	leases        map[string]*QueueLease
	maxConcurrent int
}

func NewQueue(maxConcurrent int) *Queue {
	if maxConcurrent <= 0 {
		maxConcurrent = 1
	}
	return &Queue{
		leases:        make(map[string]*QueueLease),
		maxConcurrent: maxConcurrent,
	}
}

var ErrNoLease = errors.New("no lease available")
var ErrLeaseExpired = errors.New("lease expired")

func (q *Queue) Acquire(ctx context.Context, key, holderID string) (*QueueLease, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if existing, ok := q.leases[key]; ok {
		if time.Now().Before(existing.ExpiresAt) {
			return nil, fmt.Errorf("lease for key %q already held", key)
		}
	}

	activeCount := 0
	for _, l := range q.leases {
		if time.Now().Before(l.ExpiresAt) {
			activeCount++
		}
	}
	if activeCount >= q.maxConcurrent {
		return nil, ErrNoLease
	}

	lease := &QueueLease{
		ID:        fmt.Sprintf("lease-%d", time.Now().UnixNano()),
		Key:       key,
		HolderID:  holderID,
		ExpiresAt: time.Now().Add(5 * time.Minute),
	}
	q.leases[key] = lease
	return lease, nil
}

func (q *Queue) Release(ctx context.Context, key string) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	_, ok := q.leases[key]
	if !ok {
		return errors.New("lease not found")
	}
	delete(q.leases, key)
	return nil
}

func (q *Queue) Exists(key string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.leases[key]
	return ok
}

func (q *Queue) ActiveCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	count := 0
	for _, l := range q.leases {
		if time.Now().Before(l.ExpiresAt) {
			count++
		}
	}
	return count
}

func (q *Queue) ExpireStale() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	count := 0
	for key, l := range q.leases {
		if time.Now().After(l.ExpiresAt) {
			delete(q.leases, key)
			count++
		}
	}
	return count
}