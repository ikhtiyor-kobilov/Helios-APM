package code

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestPoolRunsJobsOffTheCallersGoroutine(t *testing.T) {
	var (
		mu   sync.Mutex
		ran  []IndexJob
		done = make(chan struct{}, 4)
	)
	pool, err := NewPool(PoolOptions{
		Workers: 2,
		Run: func(_ context.Context, job IndexJob) error {
			mu.Lock()
			ran = append(ran, job)
			mu.Unlock()
			done <- struct{}{}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	pool.Start(context.Background())
	defer pool.Close()

	if err := pool.Submit(IndexJob{RepositoryID: 1, Full: true}); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if err := pool.Submit(IndexJob{RepositoryID: 2}); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("the pool did not run the submitted jobs")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ran) != 2 {
		t.Fatalf("ran %+v", ran)
	}
}

// Two requests for the same repository are one run. Indexing the same working
// tree twice at once is wasted parse throughput at best, and two writers
// applying two indexes of the same commit at worst.
func TestPoolRefusesADuplicateRepository(t *testing.T) {
	release := make(chan struct{})
	// Buffered: the second job runs as soon as the first is released, and a
	// test that has stopped listening must not deadlock the pool it closes.
	started := make(chan struct{}, 4)
	pool, err := NewPool(PoolOptions{
		Workers: 1,
		Run: func(context.Context, IndexJob) error {
			started <- struct{}{}
			<-release
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	pool.Start(context.Background())
	defer func() { close(release); pool.Close() }()

	if err := pool.Submit(IndexJob{RepositoryID: 7}); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	<-started
	if err := pool.Submit(IndexJob{RepositoryID: 7}); !errors.Is(err, ErrAlreadyQueued) {
		t.Fatalf("the same repository was queued twice: %v", err)
	}
	// A different repository is not blocked by it.
	if err := pool.Submit(IndexJob{RepositoryID: 8}); err != nil {
		t.Fatalf("Submit: %v", err)
	}
}

func TestPoolRejectsWhenFull(t *testing.T) {
	release := make(chan struct{})
	pool, err := NewPool(PoolOptions{
		Workers: 1, Depth: 1,
		Run: func(context.Context, IndexJob) error {
			<-release
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	pool.Start(context.Background())
	defer func() { close(release); pool.Close() }()

	// One job occupies the worker, one fills the queue, and the third has
	// nowhere to go. A queue that grew without bound would turn a stuck
	// indexer into an out-of-memory kill.
	var full error
	for i := 1; i <= 12 && full == nil; i++ {
		full = pool.Submit(IndexJob{RepositoryID: int64(i)})
	}
	if !errors.Is(full, ErrQueueFull) {
		t.Fatalf("the queue accepted more than its depth: %v", full)
	}
}

// The service hands work to the queue rather than doing it on the caller's
// goroutine, and says so through the repository's own status.
func TestServiceSubmitIndexQueues(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store).WithGit(func(Repository) Git { return testTree() })
	queue := &recordingQueue{}
	service.WithQueue(queue)

	if err := service.SubmitIndex(context.Background(), 1, true); err != nil {
		t.Fatalf("SubmitIndex: %v", err)
	}
	if len(queue.jobs) != 1 || queue.jobs[0].RepositoryID != 1 || !queue.jobs[0].Full {
		t.Fatalf("queued %+v", queue.jobs)
	}
	// The console polls the repository, so the status has to say what happened
	// before the response comes back.
	if len(store.statuses) != 1 || store.statuses[0] != StatusIndexing {
		t.Fatalf("statuses = %+v", store.statuses)
	}

	// An unknown repository is refused before anything is queued.
	if err := service.SubmitIndex(context.Background(), 99, false); err == nil {
		t.Fatal("a repository that does not exist was queued")
	}
	if len(queue.jobs) != 1 {
		t.Fatalf("queued %+v", queue.jobs)
	}

	// Without a queue the caller is told, rather than silently getting a
	// synchronous run it did not ask for.
	plain := NewService(store)
	if err := plain.SubmitIndex(context.Background(), 1, false); !errors.Is(err, ErrNoQueue) {
		t.Fatalf("a service with no queue reported %v", err)
	}
}

type recordingQueue struct {
	mu   sync.Mutex
	jobs []IndexJob
}

func (q *recordingQueue) Submit(job IndexJob) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.jobs = append(q.jobs, job)
	return nil
}
