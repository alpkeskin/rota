package services

import "testing"

// Get and ListByPool hand out snapshots: the job's goroutine keeps writing
// to the stored job while a handler encodes what it got.
func TestJobStoreReturnsSnapshots(t *testing.T) {
	s := &HCJobStore{jobs: map[string]*HCJob{}}
	job := s.Create(3, "p", "", 1)
	got, _ := s.Get(job.ID)
	listed := s.ListByPool(3)[0]
	s.Update(job.ID, func(j *HCJob) { j.Progress = 5 })
	if got.Progress != 0 || listed.Progress != 0 {
		t.Fatalf("snapshot changed after Update: get %d, list %d", got.Progress, listed.Progress)
	}
}
