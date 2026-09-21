package services

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// TestJobStoreReturnsSnapshots: Get and ListByPool hand out snapshots: the
// job's goroutine keeps writing to the stored job while a handler encodes
// what it got.
func TestJobStoreReturnsSnapshots(t *testing.T) {
	s := newHCJobStore(8)
	job, err := s.Create(HCJobKindPool, 3, "p", "", 1, nil, func(s *HCJobStore, j *HCJob) {})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	got, _ := s.Get(job.ID)
	listed := s.ListByPool(3)[0]
	s.Update(job.ID, func(j *HCJob) { j.Progress = 5 })
	if got.Progress != 0 || listed.Progress != 0 {
		t.Fatalf("snapshot changed after Update: get %d, list %d", got.Progress, listed.Progress)
	}
}

func TestHCJobStore_consumerSurvivesJobPanic(t *testing.T) {
	store := newHCJobStore(8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store.Start(ctx, nil)

	var panicked atomic.Bool
	done := make(chan struct{}, 1)

	if _, err := store.Create(HCJobKindProxy, 0, "", "", 1, []int{1}, func(s *HCJobStore, job *HCJob) {
		if !panicked.Swap(true) {
			panic("test panic")
		}
		s.finishDone(job.ID)
	}); err != nil {
		t.Fatalf("create first job: %v", err)
	}

	if _, err := store.Create(HCJobKindProxy, 0, "", "", 1, []int{2}, func(s *HCJobStore, job *HCJob) {
		s.finishDone(job.ID)
		close(done)
	}); err != nil {
		t.Fatalf("create second job: %v", err)
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("second job was not processed after first job panic")
	}

	jobs := store.ListByKind(HCJobKindProxy)
	var failed, completed int
	for _, j := range jobs {
		switch j.Status {
		case HCJobFailed:
			failed++
		case HCJobDone:
			completed++
		}
	}
	if failed != 1 {
		t.Fatalf("expected 1 failed job after panic, got %d", failed)
	}
	if completed != 1 {
		t.Fatalf("expected 1 completed job after consumer recovery, got %d", completed)
	}
}

func TestHCJobStore_requeueRunningOnConsumerRestart(t *testing.T) {
	store := newHCJobStore(4)
	store.jobs["stuck"] = &HCJob{
		ID:     "stuck",
		Kind:   HCJobKindPool,
		Status: HCJobRunning,
	}
	store.ctx = context.Background()

	store.requeueInterruptedJobs()

	select {
	case id := <-store.queue:
		if id != "stuck" {
			t.Fatalf("requeued id = %q, want stuck", id)
		}
	case <-time.After(time.Second):
		t.Fatal("running job was not requeued")
	}

	j, ok := store.Get("stuck")
	if !ok || j.Status != HCJobPending {
		t.Fatalf("job status = %v, want pending", j.Status)
	}
}

func TestHCJobStore_queueFullReturnsError(t *testing.T) {
	// queueCap=1 with the consumer NOT started, so the queue fills up.
	store := newHCJobStore(1)

	if _, err := store.Create(HCJobKindOrphan, 0, "Orphan proxies", "", 0, nil,
		func(s *HCJobStore, job *HCJob) {}); err != nil {
		t.Fatalf("first create: %v", err)
	}

	// The second create must be rejected immediately (no blocking).
	done := make(chan error, 1)
	go func() {
		_, e := store.Create(HCJobKindOrphan, 0, "Orphan proxies", "", 0, nil,
			func(s *HCJobStore, job *HCJob) {})
		done <- e
	}()

	select {
	case e := <-done:
		if e != ErrQueueFull {
			t.Fatalf("second create error = %v, want ErrQueueFull", e)
		}
	case <-time.After(time.Second):
		t.Fatal("second create blocked; it must return immediately when the queue is full")
	}
}

func TestHCJobStore_queuePending(t *testing.T) {
	store := newHCJobStore(8)

	store.mu.Lock()
	store.jobs["pending"] = &HCJob{ID: "pending", Kind: HCJobKindOrphan, Status: HCJobPending, Total: 10}
	store.jobs["running"] = &HCJob{ID: "running", Kind: HCJobKindOrphan, Status: HCJobRunning, Total: 20, Progress: 5}
	store.jobs["done"] = &HCJob{ID: "done", Kind: HCJobKindOrphan, Status: HCJobDone, Total: 30}
	store.mu.Unlock()

	// pending -> Total (10); running -> Total - Progress (15); done -> 0.
	if got := store.QueuePending(); got != 25 {
		t.Fatalf("QueuePending = %d, want 25", got)
	}
}
<<<<<<< HEAD
=======

func TestHCJobStore_FindActivePoolJob(t *testing.T) {
	store := newHCJobStore(8)
	now := time.Now()

	store.mu.Lock()
	store.jobs["done"] = &HCJob{ID: "done", Kind: HCJobKindPool, PoolID: 7, Status: HCJobDone, StartedAt: now.Add(3 * time.Minute)}
	store.jobs["running"] = &HCJob{ID: "running", Kind: HCJobKindPool, PoolID: 7, Status: HCJobRunning, StartedAt: now}
	store.jobs["other-pool"] = &HCJob{ID: "other-pool", Kind: HCJobKindPool, PoolID: 8, Status: HCJobRunning, StartedAt: now.Add(4 * time.Minute)}
	store.mu.Unlock()

	if j, ok := store.FindActivePoolJob(7); !ok || j.ID != "running" {
		t.Fatalf("FindActivePoolJob(7) = (%v, %v), want the running job", j, ok)
	}

	// A newer pending job for the same pool takes precedence.
	store.mu.Lock()
	store.jobs["pending"] = &HCJob{ID: "pending", Kind: HCJobKindPool, PoolID: 7, Status: HCJobPending, StartedAt: now.Add(5 * time.Minute)}
	store.mu.Unlock()

	if j, ok := store.FindActivePoolJob(7); !ok || j.ID != "pending" {
		t.Fatalf("FindActivePoolJob(7) = (%v, %v), want the newest pending job", j, ok)
	}

	// A running job for a different pool is returned for that pool.
	if j, ok := store.FindActivePoolJob(8); !ok || j.ID != "other-pool" {
		t.Fatalf("FindActivePoolJob(8) = (%v, %v), want the other pool's job", j, ok)
	}

	// No active job for pool 9.
	if _, ok := store.FindActivePoolJob(9); ok {
		t.Fatal("FindActivePoolJob(9) found a job, want none")
	}
}

// fakeOrphanChecker is a scripted orphanChecker for unit tests.
type fakeOrphanChecker struct {
	calls atomic.Int32
}

func (f *fakeOrphanChecker) CheckAllProxies(ctx context.Context) ([]models.ProxyTestResult, error) {
	f.calls.Add(1)
	return nil, nil
}

// fakeIdleChecker is a scripted idleOrphanCheckerWithProgress for unit tests.
type fakeIdleChecker struct {
	calls atomic.Int32
}

func (f *fakeIdleChecker) CheckOrphanIdleProxiesWithProgress(
	ctx context.Context,
	onProgress func(checked, active, failed int),
	immediate bool,
	jobID string,
) ([]models.ProxyTestResult, error) {
	f.calls.Add(1)
	return nil, nil
}

// TestRunPoolHealthCheckAsync_Dedup verifies the pool sweep guard: with an
// in-flight pool job, a repeat trigger for the same pool returns it instead
// of queueing a duplicate sweep.
func TestRunPoolHealthCheckAsync_Dedup(t *testing.T) {
	ensureGlobalJobStoreQueue(t)
	store := GetJobStore()

	store.mu.Lock()
	store.jobs["existing-pool"] = &HCJob{ID: "existing-pool", Kind: HCJobKindPool, PoolID: 7,
		PoolName: "p7", Status: HCJobRunning, StartedAt: time.Now()}
	store.mu.Unlock()
	t.Cleanup(func() {
		store.Update("existing-pool", func(j *HCJob) { j.Status = HCJobDone })
	})

	job, err := RunPoolHealthCheckAsync(context.Background(), nil, 7, "p7", "", 0)
	if err != nil {
		t.Fatalf("RunPoolHealthCheckAsync: %v", err)
	}
	if job.ID != "existing-pool" {
		t.Fatalf("job = %s, want the existing job (no duplicate queued)", job.ID)
	}
	if jobs := store.ListByPool(7); len(jobs) != 1 {
		t.Fatalf("pool 7 jobs = %d, want 1", len(jobs))
	}
}

// TestRunOrphanHealthCheckAsync_Dedup verifies the orphan sweep guard: a
// repeat trigger returns the in-flight orphan job instead of queueing a
// duplicate sweep.
func TestRunOrphanHealthCheckAsync_Dedup(t *testing.T) {
	ensureGlobalJobStoreQueue(t)
	store := GetJobStore()
	fake := &fakeOrphanChecker{}

	first, err := RunOrphanHealthCheckAsync(context.Background(), fake, true)
	if err != nil {
		t.Fatalf("first RunOrphanHealthCheckAsync: %v", err)
	}
	second, err := RunOrphanHealthCheckAsync(context.Background(), fake, true)
	if err != nil {
		t.Fatalf("second RunOrphanHealthCheckAsync: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("second trigger returned job %s, want the in-flight job %s", second.ID, first.ID)
	}
	active := 0
	for _, j := range store.ListByKind(HCJobKindOrphan) {
		if j.Status == HCJobPending || j.Status == HCJobRunning {
			active++
		}
	}
	if active != 1 {
		t.Fatalf("active orphan jobs = %d, want 1 (no duplicate queued)", active)
	}
	t.Cleanup(func() {
		store.Update(first.ID, func(j *HCJob) { j.Status = HCJobDone })
	})
}

// TestRunIdleOrphanHealthCheckAsync_Dedup verifies the idle sweep guard: a
// repeat trigger returns the in-flight idle job instead of queueing a
// duplicate sweep.
func TestRunIdleOrphanHealthCheckAsync_Dedup(t *testing.T) {
	ensureGlobalJobStoreQueue(t)
	store := GetJobStore()
	fake := &fakeIdleChecker{}

	first, err := RunIdleOrphanHealthCheckAsync(context.Background(), fake, true)
	if err != nil {
		t.Fatalf("first RunIdleOrphanHealthCheckAsync: %v", err)
	}
	second, err := RunIdleOrphanHealthCheckAsync(context.Background(), fake, true)
	if err != nil {
		t.Fatalf("second RunIdleOrphanHealthCheckAsync: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("second trigger returned job %s, want the in-flight job %s", second.ID, first.ID)
	}
	active := 0
	for _, j := range store.ListByKind(HCJobKindIdle) {
		if j.Status == HCJobPending || j.Status == HCJobRunning {
			active++
		}
	}
	if active != 1 {
		t.Fatalf("active idle jobs = %d, want 1 (no duplicate queued)", active)
	}
	t.Cleanup(func() {
		store.Update(first.ID, func(j *HCJob) { j.Status = HCJobDone })
	})
}

// fakeProxyIDsChecker is a scripted proxyIDsCheckerWithProgress for unit tests.
type fakeProxyIDsChecker struct {
	results []models.ProxyTestResult
	err     error
	calls   atomic.Int32
}

func (f *fakeProxyIDsChecker) CheckProxiesWithProgress(
	ctx context.Context,
	proxyIDs []int,
	onProgress func(checked, active, failed int),
	immediate bool,
	jobID string,
) ([]models.ProxyTestResult, error) {
	f.calls.Add(1)
	if f.err != nil {
		return nil, f.err
	}
	return f.results, nil
}

// TestRunProxyHealthCheckAsync verifies the bulk "test selected" job: it is
// created with kind=proxy, the selected ids, and a default worker count; the
// runner applies the checker results and finishes the job done.
func TestRunProxyHealthCheckAsync(t *testing.T) {
	// RunProxyHealthCheckAsync enqueues on the global store; give it a queue.
	ensureGlobalJobStoreQueue(t)
	store := GetJobStore()

	fake := &fakeProxyIDsChecker{results: []models.ProxyTestResult{
		{ID: 1, Status: "active"},
		{ID: 2, Status: "active"},
		{ID: 3, Status: "failed"},
	}}

	job, err := RunProxyHealthCheckAsync(context.Background(), fake, []int{1, 2, 3}, 0)
	if err != nil {
		t.Fatalf("RunProxyHealthCheckAsync: %v", err)
	}
	if job.Kind != HCJobKindProxy {
		t.Fatalf("job kind = %s, want proxy", job.Kind)
	}
	if job.Total != 3 {
		t.Fatalf("job total = %d, want 3", job.Total)
	}
	if len(job.ProxyIDs) != 3 {
		t.Fatalf("job proxy_ids = %v, want 3 ids", job.ProxyIDs)
	}
	if job.Workers != 20 {
		t.Fatalf("job workers = %d, want default 20", job.Workers)
	}

	// Run the runner directly (deterministic; the queue consumer may also run
	// it, which is harmless for a scripted fake).
	job.run(store, job)

	got, ok := store.Get(job.ID)
	if !ok {
		t.Fatal("job not found after run")
	}
	if got.Status != HCJobDone {
		t.Fatalf("status = %s, want done (error: %s)", got.Status, got.Error)
	}
	if got.Active != 2 || got.Failed != 1 {
		t.Fatalf("active/failed = %d/%d, want 2/1", got.Active, got.Failed)
	}
	if got.Progress != 3 || got.Total != 3 {
		t.Fatalf("progress/total = %d/%d, want 3/3", got.Progress, got.Total)
	}
	if fake.calls.Load() == 0 {
		t.Fatal("checker was never called")
	}
}
>>>>>>> d717189 (fix(core): return in-flight pool/orphan/idle health check job on repeat trigger instead of queueing a duplicate)
