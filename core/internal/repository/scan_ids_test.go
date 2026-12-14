package repository

import (
	"errors"
	"testing"
)

// fakeIDRows yields ids, then reports err as the reason iteration stopped,
// like pgx when the connection drops mid-result.
type fakeIDRows struct {
	ids []int
	i   int
	err error
}

func (f *fakeIDRows) Next() bool { f.i++; return f.i <= len(f.ids) }
func (f *fakeIDRows) Scan(dest ...any) error {
	*dest[0].(*int) = f.ids[f.i-1]
	return nil
}
func (f *fakeIDRows) Err() error { return f.err }
func (f *fakeIDRows) Close()     {}

// A read cut short is an error, not a smaller result: pool sync would
// otherwise drop every member it did not get to.
func TestScanIDsReportsCutShortRead(t *testing.T) {
	set := map[int]bool{}
	cut := errors.New("conn closed")
	if err := scanIDs(&fakeIDRows{ids: []int{1, 2}, err: cut}, set); !errors.Is(err, cut) {
		t.Fatalf("scanIDs = %v, want %v", err, cut)
	}
	set = map[int]bool{}
	if err := scanIDs(&fakeIDRows{ids: []int{1, 2}}, set); err != nil || len(set) != 2 {
		t.Fatalf("scanIDs = %v, set %v", err, set)
	}
}
