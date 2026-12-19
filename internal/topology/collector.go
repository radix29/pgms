package topology

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/radix29/pgmo"
)

const (
	DefaultMaxConcurrent     = 2
	DefaultConnectionTimeout = 8 * time.Second
	DefaultPassTimeout       = 30 * time.Second
)

type Reader interface {
	Info(context.Context) (*pgmo.ServerInfo, error)
	RecoveryStatus(context.Context) (*pgmo.RecoveryStatus, error)
	WALSenders(context.Context) ([]*pgmo.WALSender, error)
	ReplicationSlots(context.Context) ([]*pgmo.ReplicationSlot, error)
	WALReceiver(context.Context) (*pgmo.WALReceiver, error)
	Subscriptions(context.Context, pgmo.ObjectFilter) ([]*pgmo.Subscription, error)
	SubscriptionWorkers(context.Context) ([]*pgmo.SubscriptionWorker, error)
}

// Connection is a snapshot of an already registered, authorized app
// connection. Reader must wrap that open session; Collector never constructs
// a connection or uses Route to dial anything.
type Connection struct {
	ID, Label, Route string
	Open             bool
	Reader           Reader
}
type Config struct {
	MaxConcurrent                  int
	ConnectionTimeout, PassTimeout time.Duration
	Now                            func() time.Time
}
type Collector struct {
	cfg     Config
	refresh sync.Mutex
}

func NewCollector(cfg Config) *Collector {
	if cfg.MaxConcurrent < 1 {
		cfg.MaxConcurrent = DefaultMaxConcurrent
	}
	if cfg.ConnectionTimeout <= 0 {
		cfg.ConnectionTimeout = DefaultConnectionTimeout
	}
	if cfg.PassTimeout <= 0 {
		cfg.PassTimeout = DefaultPassTimeout
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Collector{cfg: cfg}
}

var ErrRefreshInProgress = errors.New("topology refresh already in progress")

// Refresh samples a fixed set of registered connections. Concurrent refresh
// requests are rejected (never queued); each pass has a global deadline and a
// bounded worker pool, with one serial reader per connection.
func (c *Collector) Refresh(ctx context.Context, connections []Connection) (Snapshot, error) {
	if !c.refresh.TryLock() {
		return Snapshot{}, ErrRefreshInProgress
	}
	defer c.refresh.Unlock()
	started := c.cfg.Now()
	passCtx, cancel := context.WithTimeout(ctx, c.cfg.PassTimeout)
	defer cancel()
	snap := Snapshot{StartedAt: started, Nodes: make([]Node, len(connections))}
	jobs := make(chan int)
	results := make(chan connectionResult, len(connections))
	workers := c.cfg.MaxConcurrent
	if workers > len(connections) {
		workers = len(connections)
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				results <- c.collectOne(index, passCtx, connections[index])
			}
		}()
	}
	go func() {
		defer close(jobs)
		for i := range connections {
			select {
			case jobs <- i:
			case <-passCtx.Done():
				return
			}
		}
	}()
	go func() { wg.Wait(); close(results) }()
	ordered := make([]connectionResult, len(connections))
	for r := range results {
		ordered[r.index] = r
	}
	// Assemble by registration order so snapshots stay deterministic even when
	// server response times differ.
	for i, conn := range connections {
		r := ordered[i]
		if r.node.ID == "" {
			snap.Nodes[i] = failedNode(conn, passCtx.Err(), c.cfg.Now())
			continue
		}
		snap.Nodes[i] = r.node
		snap.Errors = append(snap.Errors, r.errors...)
		snap.Senders = append(snap.Senders, r.senders...)
		snap.Receivers = append(snap.Receivers, r.receivers...)
		snap.Subscriptions = append(snap.Subscriptions, r.subscriptions...)
		snap.Slots = append(snap.Slots, r.slots...)
		snap.Workers = append(snap.Workers, r.workers...)
	}
	snap.CompletedAt = c.cfg.Now()
	snap.DeriveRelationships()
	return snap, nil
}

type connectionResult struct {
	index         int
	node          Node
	senders       []SenderObservation
	receivers     []ReceiverObservation
	subscriptions []SubscriptionObservation
	slots         []SlotObservation
	workers       []WorkerObservation
	errors        []ConnectionError
}

func failedNode(conn Connection, err error, at time.Time) Node {
	state := ResultCanceled
	if errors.Is(err, context.DeadlineExceeded) {
		state = ResultTimedOut
	}
	n := Node{ID: conn.ID, Label: conn.Label, Route: conn.Route, Open: conn.Open, Role: RoleUnknown, Results: map[Family]FamilyResult{}}
	for _, f := range []Family{FamilyInfo, FamilyRole, FamilySenders, FamilySlots, FamilyReceiver, FamilySubscriptions, FamilyWorkers} {
		n.Results[f] = FamilyResult{State: state, Err: errorString(err), CollectedAt: at}
	}
	return n
}
func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
func (c *Collector) collectOne(index int, passCtx context.Context, conn Connection) connectionResult {
	at := c.cfg.Now()
	r := connectionResult{index: index, node: Node{ID: conn.ID, Label: conn.Label, Route: conn.Route, Open: conn.Open, Role: RoleUnknown, Results: map[Family]FamilyResult{}}}
	if !conn.Open || conn.Reader == nil {
		for _, f := range []Family{FamilyInfo, FamilyRole, FamilySenders, FamilySlots, FamilyReceiver, FamilySubscriptions, FamilyWorkers} {
			r.node.Results[f] = FamilyResult{State: ResultClosed, CollectedAt: at}
		}
		r.errors = append(r.errors, ConnectionError{conn.ID, ResultClosed, "registered connection is closed or unavailable"})
		return r
	}
	ctx, cancel := context.WithTimeout(passCtx, c.cfg.ConnectionTimeout)
	defer cancel()
	familyError := func(f Family, err error) {
		state := ResultFailed
		if errors.Is(err, context.DeadlineExceeded) {
			state = ResultTimedOut
		}
		if errors.Is(err, context.Canceled) {
			state = ResultCanceled
		}
		r.node.Results[f] = FamilyResult{State: state, Err: err.Error(), CollectedAt: c.cfg.Now()}
		r.errors = append(r.errors, ConnectionError{conn.ID, state, fmt.Sprintf("%s: %v", f, err)})
	}
	familyOK := func(f Family, n int, sampled time.Time) {
		state := ResultObserved
		if n == 0 {
			state = ResultNoRows
		}
		r.node.Results[f] = FamilyResult{State: state, SampledAt: sampled, CollectedAt: c.cfg.Now()}
	}
	info, infoErr := conn.Reader.Info(ctx)
	if infoErr != nil {
		familyError(FamilyInfo, infoErr)
	} else if info == nil {
		familyError(FamilyInfo, errors.New("nil server info"))
	} else {
		r.node.Version = info.VersionString
		r.node.ServerStart = info.StartTime
		familyOK(FamilyInfo, 1, info.ReadTime)
	}
	role, err := conn.Reader.RecoveryStatus(ctx)
	if err != nil {
		familyError(FamilyRole, err)
	} else if role == nil {
		familyError(FamilyRole, errors.New("nil recovery status"))
	} else {
		r.node.Role = RolePrimary
		if role.InRecovery {
			r.node.Role = RoleStandby
		}
		r.node.RoleSampledAt = role.SampledAt
		familyOK(FamilyRole, 1, role.SampledAt)
	}
	if ctx.Err() == nil {
		rows, e := conn.Reader.WALSenders(ctx)
		if e != nil {
			familyError(FamilySenders, e)
		} else {
			for _, row := range rows {
				if row == nil {
					continue
				}
				sampled := row.SampledAt
				if sampled.IsZero() {
					sampled = c.cfg.Now()
				}
				r.senders = append(r.senders, SenderObservation{ObserverID: conn.ID, SampledAt: sampled, CollectedAt: c.cfg.Now(), PID: row.PID, BackendStart: row.BackendStart, ApplicationName: row.ApplicationName, ClientAddr: row.ClientAddr, ClientHostname: row.ClientHostname, ClientPort: row.ClientPort, State: row.State, SyncState: row.SyncState, SlotName: row.SlotName, DetailsHidden: row.DetailsHidden})
			}
			if len(rows) > 0 {
				allHidden := true
				for _, row := range rows {
					if row != nil && !row.DetailsHidden {
						allHidden = false
						break
					}
				}
				if allHidden {
					r.node.Results[FamilySenders] = FamilyResult{State: ResultHidden, CollectedAt: c.cfg.Now()}
				} else {
					familyOK(FamilySenders, len(rows), time.Time{})
				}
			} else {
				familyOK(FamilySenders, 0, time.Time{})
			}
		}
	}
	if ctx.Err() == nil {
		rows, e := conn.Reader.ReplicationSlots(ctx)
		if e != nil {
			familyError(FamilySlots, e)
		} else {
			for _, row := range rows {
				if row == nil {
					continue
				}
				r.slots = append(r.slots, SlotObservation{ObserverID: conn.ID, CollectedAt: c.cfg.Now(), Name: row.Name, Type: row.Type, Database: row.Database, Active: row.Active, ActivePID: row.ActivePID})
			}
			familyOK(FamilySlots, len(rows), time.Time{})
		}
	}
	// Slot type is joined locally after both independent calls. The row reads
	// remain separate and their sample race is represented in provenance.
	types := map[string]string{}
	for _, slot := range r.slots {
		types[slot.Name] = slot.Type
	}
	for i := range r.senders {
		if r.senders[i].SlotType == "" {
			r.senders[i].SlotType = types[r.senders[i].SlotName]
		}
	}
	if ctx.Err() == nil {
		row, e := conn.Reader.WALReceiver(ctx)
		if e != nil {
			familyError(FamilyReceiver, e)
		} else if row == nil {
			familyOK(FamilyReceiver, 0, time.Time{})
		} else {
			sampled := row.SampledAt
			if sampled.IsZero() {
				sampled = c.cfg.Now()
			}
			collected := c.cfg.Now()
			r.receivers = append(r.receivers, ReceiverObservation{ObserverID: conn.ID, SampledAt: sampled, CollectedAt: collected, PID: row.PID, Status: row.Status, SenderHost: row.SenderHost, SenderPort: row.SenderPort, SlotName: row.SlotName, ReceiveTimeline: row.ReceiveStartTimeline, ReceivedTimeline: row.ReceivedTimeline, DetailsHidden: row.DetailsHidden})
			if row.DetailsHidden {
				r.node.Results[FamilyReceiver] = FamilyResult{State: ResultHidden, SampledAt: sampled, CollectedAt: collected}
			} else {
				familyOK(FamilyReceiver, 1, sampled)
			}
		}
	}
	if ctx.Err() == nil {
		rows, e := conn.Reader.Subscriptions(ctx, pgmo.ObjectFilter{})
		if e != nil {
			familyError(FamilySubscriptions, e)
		} else {
			for _, row := range rows {
				if row == nil {
					continue
				}
				r.subscriptions = append(r.subscriptions, SubscriptionObservation{ObserverID: conn.ID, SampledAt: c.cfg.Now(), CollectedAt: c.cfg.Now(), Database: row.Database, Name: row.Name, SlotName: row.SlotName, Enabled: row.Enabled, Publications: append([]string(nil), row.Publications...), DetailsHidden: row.ConnInfoHidden})
			}
			familyOK(FamilySubscriptions, len(rows), time.Time{})
		}
	}
	if ctx.Err() == nil {
		rows, e := conn.Reader.SubscriptionWorkers(ctx)
		if e != nil {
			familyError(FamilyWorkers, e)
		} else {
			for _, row := range rows {
				if row == nil {
					continue
				}
				r.workers = append(r.workers, WorkerObservation{ObserverID: conn.ID, SampledAt: row.SampledAt, CollectedAt: c.cfg.Now(), Database: row.Database, Subscription: row.Subscription, Type: row.WorkerType, PID: row.PID})
			}
			familyOK(FamilyWorkers, len(rows), time.Time{})
		}
	}
	if ctx.Err() != nil {
		for _, f := range []Family{FamilySenders, FamilySlots, FamilyReceiver, FamilySubscriptions, FamilyWorkers} {
			if _, ok := r.node.Results[f]; !ok {
				familyError(f, ctx.Err())
			}
		}
	}
	return r
}

// pgmo.Server is the only production reader used by the application adapter.
// Callers pass the Server from an already open, explicitly registered
// ServerConn; this package has no Connect or dial path.
var _ Reader = (*pgmo.Server)(nil)
