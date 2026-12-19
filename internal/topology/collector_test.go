package topology

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

type fakeReader struct {
	info     *pgmo.ServerInfo
	role     *pgmo.RecoveryStatus
	senders  []*pgmo.WALSender
	slots    []*pgmo.ReplicationSlot
	receiver *pgmo.WALReceiver
	subs     []*pgmo.Subscription
	workers  []*pgmo.SubscriptionWorker
	errors   map[Family]error
	delay    time.Duration
	block    chan struct{}
	active   *atomic.Int32
	maximum  *atomic.Int32
	calls    *atomic.Int32
}

func (f *fakeReader) call(ctx context.Context, fam Family) error {
	if f.calls != nil {
		f.calls.Add(1)
	}
	if f.active != nil {
		n := f.active.Add(1)
		defer f.active.Add(-1)
		for {
			old := f.maximum.Load()
			if n <= old || f.maximum.CompareAndSwap(old, n) {
				break
			}
		}
	}
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	} else if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return f.errors[fam]
}
func (f *fakeReader) Info(c context.Context) (*pgmo.ServerInfo, error) {
	if e := f.call(c, FamilyInfo); e != nil {
		return nil, e
	}
	return f.info, nil
}
func (f *fakeReader) RecoveryStatus(c context.Context) (*pgmo.RecoveryStatus, error) {
	if e := f.call(c, FamilyRole); e != nil {
		return nil, e
	}
	return f.role, nil
}
func (f *fakeReader) WALSenders(c context.Context) ([]*pgmo.WALSender, error) {
	if e := f.call(c, FamilySenders); e != nil {
		return nil, e
	}
	return f.senders, nil
}
func (f *fakeReader) ReplicationSlots(c context.Context) ([]*pgmo.ReplicationSlot, error) {
	if e := f.call(c, FamilySlots); e != nil {
		return nil, e
	}
	return f.slots, nil
}
func (f *fakeReader) WALReceiver(c context.Context) (*pgmo.WALReceiver, error) {
	if e := f.call(c, FamilyReceiver); e != nil {
		return nil, e
	}
	return f.receiver, nil
}
func (f *fakeReader) Subscriptions(c context.Context, _ pgmo.ObjectFilter) ([]*pgmo.Subscription, error) {
	if e := f.call(c, FamilySubscriptions); e != nil {
		return nil, e
	}
	return f.subs, nil
}
func (f *fakeReader) SubscriptionWorkers(c context.Context) ([]*pgmo.SubscriptionWorker, error) {
	if e := f.call(c, FamilyWorkers); e != nil {
		return nil, e
	}
	return f.workers, nil
}
func goodReader() *fakeReader {
	return &fakeReader{info: &pgmo.ServerInfo{VersionString: "18.7", StartTime: time.Unix(1, 0), ReadTime: time.Unix(10, 0)}, role: &pgmo.RecoveryStatus{SampledAt: time.Unix(10, 0)}, senders: []*pgmo.WALSender{}, slots: []*pgmo.ReplicationSlot{}, subs: []*pgmo.Subscription{}, workers: []*pgmo.SubscriptionWorker{}}
}
func conn(id string, r Reader) Connection {
	return Connection{ID: id, Label: id, Route: "db.example:5432", Open: true, Reader: r}
}

func TestRefreshStandaloneAndDirectPhysicalLogicalObservations(t *testing.T) {
	r := goodReader()
	r.senders = []*pgmo.WALSender{{PID: 1, ApplicationName: "sync", SlotName: "sync_slot", State: "streaming", SyncState: "sync", SampledAt: time.Unix(10, 0)}, {PID: 2, ApplicationName: "async", SlotName: "async_slot", State: "streaming", SyncState: "async", SampledAt: time.Unix(10, 0)}, {PID: 3, ApplicationName: "logical", SlotName: "logical_slot", State: "streaming", SampledAt: time.Unix(10, 0)}}
	r.slots = []*pgmo.ReplicationSlot{{Name: "sync_slot", Type: "physical"}, {Name: "async_slot", Type: "physical"}, {Name: "logical_slot", Type: "logical"}}
	s, err := NewCollector(Config{}).Refresh(context.Background(), []Connection{conn("primary", r)})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Nodes) != 1 || s.Nodes[0].Role != RolePrimary {
		t.Fatalf("standalone node=%+v", s.Nodes)
	}
	if len(s.Relationships) != 3 || s.Relationships[0].Kind != Physical || s.Relationships[2].Kind != Logical {
		t.Fatalf("physical/logical links=%+v", s.Relationships)
	}
	if got := []string{s.Senders[0].SlotType, s.Senders[1].SlotType, s.Senders[2].SlotType}; got[0] != "physical" || got[1] != "physical" || got[2] != "logical" {
		t.Fatalf("sender slot types after slot read = %v", got)
	}
}
func TestRefreshCascadingAndDuplicateApplicationNames(t *testing.T) {
	p := goodReader()
	p.senders = []*pgmo.WALSender{{PID: 1, ApplicationName: "same", BackendStart: time.Unix(1, 0), SampledAt: time.Unix(10, 0)}, {PID: 2, ApplicationName: "same", BackendStart: time.Unix(2, 0), SampledAt: time.Unix(10, 0)}}
	cascade := goodReader()
	cascade.role.InRecovery = true
	cascade.senders = []*pgmo.WALSender{{PID: 3, ApplicationName: "cascade", SampledAt: time.Unix(10, 0)}}
	s, _ := NewCollector(Config{}).Refresh(context.Background(), []Connection{conn("p", p), conn("c", cascade)})
	if len(s.Relationships) != 3 || s.Relationships[0].ToID == s.Relationships[1].ToID {
		t.Fatalf("duplicate names/cascade merged: %+v", s.Relationships)
	}
	if s.Nodes[1].Role != RoleStandby {
		t.Fatalf("cascade role=%s", s.Nodes[1].Role)
	}
}
func TestPartialVisibilityFailureAndTimeoutPerFamily(t *testing.T) {
	r := goodReader()
	r.errors = map[Family]error{FamilySenders: errors.New("permission denied"), FamilySlots: errors.New("catalog unavailable")}
	r.receiver = &pgmo.WALReceiver{PID: 5, Status: "streaming", SenderHost: "upstream", SenderPort: 5432, ReceiveStartTimeline: 2, ReceivedTimeline: 3}
	s, _ := NewCollector(Config{ConnectionTimeout: 30 * time.Millisecond}).Refresh(context.Background(), []Connection{conn("restricted", r)})
	if s.Nodes[0].Results[FamilySenders].State != ResultFailed || s.Nodes[0].Results[FamilyReceiver].State != ResultObserved || len(s.Receivers) != 1 {
		t.Fatalf("partial family result=%+v", s.Nodes[0])
	}
	slow := goodReader()
	slow.block = make(chan struct{})
	s, _ = NewCollector(Config{ConnectionTimeout: 10 * time.Millisecond}).Refresh(context.Background(), []Connection{conn("slow", slow)})
	if s.Nodes[0].Results[FamilySenders].State != ResultTimedOut {
		t.Fatalf("timeout state=%+v", s.Nodes[0].Results)
	}
}
func TestReceiverKeepsServerSampleAndLocalCollectionTimes(t *testing.T) {
	serverSample := time.Unix(20, 0)
	collected := time.Unix(30, 0)
	r := goodReader()
	r.receiver = &pgmo.WALReceiver{PID: 5, Status: "streaming", SenderHost: "primary", SenderPort: 5432, SlotName: "slot", SampledAt: serverSample}
	s, err := NewCollector(Config{Now: func() time.Time { return collected }}).Refresh(context.Background(), []Connection{conn("standby", r)})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Receivers) != 1 || !s.Receivers[0].SampledAt.Equal(serverSample) || !s.Receivers[0].CollectedAt.Equal(collected) {
		t.Fatalf("receiver provenance=%+v", s.Receivers)
	}
	result := s.Nodes[0].Results[FamilyReceiver]
	if !result.SampledAt.Equal(serverSample) || !result.CollectedAt.Equal(collected) {
		t.Fatalf("receiver family provenance=%+v", result)
	}
}

func TestRefreshConcurrencyBoundAndPassCancellation(t *testing.T) {
	var active, max atomic.Int32
	readers := make([]Connection, 7)
	for i := range readers {
		r := goodReader()
		r.delay = 3 * time.Millisecond
		r.active = &active
		r.maximum = &max
		readers[i] = conn(string(rune('a'+i)), r)
	}
	s, err := NewCollector(Config{MaxConcurrent: 2, ConnectionTimeout: time.Second, PassTimeout: time.Second}).Refresh(context.Background(), readers)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Nodes) != len(readers) || max.Load() > 2 {
		t.Fatalf("nodes=%d max concurrency=%d", len(s.Nodes), max.Load())
	}
	block := make(chan struct{})
	r := goodReader()
	r.block = block
	collector := NewCollector(Config{ConnectionTimeout: time.Second, PassTimeout: time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _, _ = collector.Refresh(ctx, []Connection{conn("cancel", r)}) }()
	time.Sleep(time.Millisecond)
	if _, err := collector.Refresh(context.Background(), nil); !errors.Is(err, ErrRefreshInProgress) {
		t.Fatalf("overlap error=%v", err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("canceled refresh did not finish")
	}
}

func TestRefreshCancellationResponsivenessAcrossInventories(t *testing.T) {
	for _, size := range []int{50, 250, 500} {
		t.Run(fmt.Sprintf("connections_%d", size), func(t *testing.T) {
			var calls atomic.Int32
			block := make(chan struct{})
			connections := make([]Connection, size)
			for i := range connections {
				r := goodReader()
				r.block = block
				r.calls = &calls
				connections[i] = conn(fmt.Sprintf("node-%03d", i), r)
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = NewCollector(Config{MaxConcurrent: 2}).Refresh(ctx, connections)
			}()
			deadline := time.Now().Add(time.Second)
			for calls.Load() < 2 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if calls.Load() < 2 {
				cancel()
				t.Fatal("synthetic refresh did not schedule both bounded workers")
			}
			canceledAt := time.Now()
			cancel()
			select {
			case <-done:
				t.Logf("inventory=%d cancellation_response=%s", size, time.Since(canceledAt))
			case <-time.After(time.Second):
				t.Fatalf("inventory=%d refresh did not stop after cancellation", size)
			}
		})
	}
}

func TestRepeatedRefreshDoesNotRetainWorkerGoroutines(t *testing.T) {
	runtime.GC()
	baseline := runtime.NumGoroutine()
	for i := range 25 {
		if _, err := NewCollector(Config{}).Refresh(context.Background(), []Connection{conn(fmt.Sprintf("node-%d", i), goodReader())}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(time.Second)
	for runtime.NumGoroutine() > baseline+2 && time.Now().Before(deadline) {
		runtime.GC()
		time.Sleep(5 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > baseline+2 {
		t.Fatalf("goroutines after 25 completed refreshes=%d; baseline=%d", got, baseline)
	}
}

func TestRefreshConnectionFailureDoesNotEraseOtherConnection(t *testing.T) {
	ok := goodReader()
	bad := Connection{ID: "offline", Label: "Offline", Open: true, Reader: nil}
	s, err := NewCollector(Config{}).Refresh(context.Background(), []Connection{conn("ok", ok), bad})
	if err != nil {
		t.Fatal(err)
	}
	if s.Nodes[0].Results[FamilyRole].State != ResultObserved || s.Nodes[1].Results[FamilyRole].State != ResultClosed {
		t.Fatalf("nodes=%+v", s.Nodes)
	}
}

type closeTrackingReader struct {
	*fakeReader
	closed *atomic.Int32
}

func (r closeTrackingReader) Close() { r.closed.Add(1) }

func TestSyntheticInventorySizesAndCallerConnectionOwnership(t *testing.T) {
	for _, size := range []int{50, 250, 500} {
		t.Run(fmt.Sprintf("connections_%d", size), func(t *testing.T) {
			var calls atomic.Int32
			var active, maximum atomic.Int32
			connections := make([]Connection, size)
			for i := range connections {
				r := goodReader()
				r.calls = &calls
				r.active = &active
				r.maximum = &maximum
				connections[i] = conn(fmt.Sprintf("node-%03d", i), r)
			}
			start := time.Now()
			snapshot, err := NewCollector(Config{MaxConcurrent: 2}).Refresh(context.Background(), connections)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
			if len(snapshot.Nodes) != size || calls.Load() != int32(size*7) {
				t.Fatalf("nodes=%d query calls=%d want nodes=%d calls=%d", len(snapshot.Nodes), calls.Load(), size, size*7)
			}
			if elapsed >= time.Second {
				t.Fatalf("synthetic pass took %s", elapsed)
			}
			if maximum.Load() > DefaultMaxConcurrent {
				t.Fatalf("maximum concurrent reads=%d want <=%d", maximum.Load(), DefaultMaxConcurrent)
			}
			t.Logf("inventory=%d query_calls=%d elapsed=%s maximum_concurrent_reads=%d", size, calls.Load(), elapsed, maximum.Load())
		})
	}

	var closed atomic.Int32
	r := closeTrackingReader{fakeReader: goodReader(), closed: &closed}
	if _, err := NewCollector(Config{}).Refresh(context.Background(), []Connection{conn("caller-owned", r)}); err != nil {
		t.Fatal(err)
	}
	if closed.Load() != 0 {
		t.Fatalf("collector closed caller-owned reader %d times", closed.Load())
	}
}

func BenchmarkCollectorSyntheticInventory(b *testing.B) {
	for _, size := range []int{50, 250, 500} {
		b.Run(fmt.Sprintf("connections_%d", size), func(b *testing.B) {
			connections := make([]Connection, size)
			for i := range connections {
				connections[i] = conn(fmt.Sprintf("node-%03d", i), goodReader())
			}
			collector := NewCollector(Config{MaxConcurrent: 2})
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := collector.Refresh(context.Background(), connections); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

var _ sync.Locker
