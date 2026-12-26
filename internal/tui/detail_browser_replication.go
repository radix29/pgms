package tui

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/core"
)

// detail_browser_replication.go is what Object Explorer Details shows of the
// replication family (P14.3; gossms's detail_browser_replication.go): a
// replication slot's, publication's and subscription's row and record, from
// the listings explorer_replication.go reads.

var (
	replicationSlotColumns = []string{"Name", "Slot Type", "Database", "Plugin", "Active", "WAL Status", "WAL distance"}
	publicationColumns     = []string{"Name", "Owner", "All Tables", "Publishes", "Via Partition Root"}
	subscriptionColumns    = []string{"Name", "Owner", "Enabled", "Publications", "Slot", "Streaming", "Two-Phase"}
)

// lsnText renders a WAL position; "" for none (pgmo's 0).
func lsnText(l pgmo.LSN) string {
	if l == 0 {
		return ""
	}
	return l.String()
}

// retainedWAL renders the WAL distance a slot holds back; "" without a restart
// position, where it holds none.
func retainedWAL(s *pgmo.ReplicationSlot) string {
	if s.RestartLSN == 0 {
		return ""
	}
	return core.FormatBytes(max(s.RetainedBytes(), 0))
}

type slotWALRetention uint8

const (
	slotWALRetentionUnknown slotWALRetention = iota
	slotWALRetentionFinite
	slotWALRetentionUnlimited
)

// readSlotWALRetention reads the effective retention limit. A missing or
// hidden setting stays unknown; NULL safe_wal_size alone cannot establish
// unlimited retention because PostgreSQL also returns NULL for lost slots.
func readSlotWALRetention(ctx context.Context, srv *pgmo.Server) slotWALRetention {
	setting, err := srv.SettingByName(ctx, "max_slot_wal_keep_size")
	if err != nil || setting == nil {
		return slotWALRetentionUnknown
	}
	return slotWALRetentionFromSetting(setting)
}

func slotWALRetentionFromSetting(setting *pgmo.Setting) slotWALRetention {
	if setting == nil {
		return slotWALRetentionUnknown
	}
	n, err := strconv.ParseInt(strings.TrimSpace(setting.Value), 10, 64)
	if err != nil {
		return slotWALRetentionUnknown
	}
	if n == -1 {
		return slotWALRetentionUnlimited
	}
	if n >= 0 {
		return slotWALRetentionFinite
	}
	return slotWALRetentionUnknown
}

// safeWALHeadroom renders a signed safe_wal_size measurement. Unlimited is
// reserved for a known unlimited setting and a slot with retained WAL that
// PostgreSQL reports as usable; missing measurements otherwise stay unknown.
func safeWALHeadroom(s *pgmo.ReplicationSlot, retention slotWALRetention) string {
	if s.SafeWALSizeValid {
		return formatSignedWALBytes(s.SafeWALSize)
	}
	if retention == slotWALRetentionUnlimited && s.RestartLSN != 0 &&
		(s.WALStatus == "reserved" || s.WALStatus == "extended") && !replicationSlotLost(s) {
		return "Unlimited"
	}
	return rdUnknown
}

// formatSignedWALBytes formats either side of zero with the same binary units
// and rounding as core.FormatBytes, while retaining the sign. Integral unit
// values omit the otherwise redundant ".0" (for example, -2048 is "-2 KB").
func formatSignedWALBytes(n int64) string {
	if n == 0 {
		return "0 B"
	}

	negative := n < 0
	magnitude := uint64(n)
	if negative {
		magnitude = uint64(-(n + 1)) + 1 // also handles math.MinInt64
	}
	if magnitude < 1024 {
		return signedPrefix(negative) + strconv.FormatUint(magnitude, 10) + " B"
	}

	const units = "KMGTPE"
	v, exp := float64(magnitude)/1024, 0
	for math.Round(v*10)/10 >= 1024 && exp < len(units)-1 {
		v /= 1024
		exp++
	}
	formatted := strconv.FormatFloat(v, 'f', 1, 64)
	formatted = strings.TrimSuffix(formatted, ".0")
	return signedPrefix(negative) + formatted + " " + units[exp:exp+1] + "B"
}

func signedPrefix(negative bool) string {
	if negative {
		return "-"
	}
	return ""
}

func replicationSlotDetail(s *pgmo.ReplicationSlot, retention slotWALRetention) *nodeDetail {
	extra := [][]string{{"Temporary", boolStr(s.Temporary)}}
	add := func(name, value string) {
		if value != "" {
			extra = append(extra, []string{name, value})
		}
	}
	if s.ActivePID != 0 {
		add("Active PID", strconv.Itoa(s.ActivePID))
	}
	add("Restart LSN", lsnText(s.RestartLSN))
	add("Confirmed Flush LSN", lsnText(s.ConfirmedFlushLSN))
	add("Current LSN", lsnText(s.CurrentLSN))
	add("Safe WAL headroom", safeWALHeadroom(s, retention))
	if s.Xmin != 0 {
		add("Xmin", strconv.FormatUint(uint64(s.Xmin), 10))
	}
	if s.CatalogXmin != 0 {
		add("Catalog Xmin", strconv.FormatUint(uint64(s.CatalogXmin), 10))
	}
	if s.Type == "logical" {
		extra = append(extra, []string{"Two-Phase", boolStr(s.TwoPhase)})
		add("Two-Phase At", lsnText(s.TwoPhaseAt))
		extra = append(extra, []string{"Failover", boolStr(s.Failover)})
	}
	if s.Synced {
		extra = append(extra, []string{"Synced", boolStr(true)})
	}
	add("Inactive Since", formatTime(s.InactiveSince))
	if s.Conflicting {
		extra = append(extra, []string{"Conflicting", boolStr(true)})
	}
	add("Invalidation Reason", s.InvalidationReason)
	return &nodeDetail{
		cells: []string{s.Name, s.Type, s.Database, s.Plugin, boolStr(s.Active), s.WALStatus, retainedWAL(s)},
		extra: extra,
	}
}

// publishedOperations is a publication's publish option, as WITH (publish
// = …) writes it.
func publishedOperations(p *pgmo.Publication) string {
	var ops []string
	for _, op := range []struct {
		on   bool
		name string
	}{{p.Insert, "insert"}, {p.Update, "update"}, {p.Delete, "delete"}, {p.Truncate, "truncate"}} {
		if op.on {
			ops = append(ops, op.name)
		}
	}
	return strings.Join(ops, ", ")
}

func publicationDetail(p *pgmo.Publication) *nodeDetail {
	var extra [][]string
	if p.AllSequences {
		extra = append(extra, []string{"All Sequences", boolStr(true)})
	}
	if p.GeneratedColumns != "" {
		extra = append(extra, []string{"Generated Columns", p.GeneratedColumns})
	}
	return &nodeDetail{
		cells: []string{p.Name, p.Owner, boolStr(p.AllTables), publishedOperations(p), boolStr(p.ViaRoot)},
		extra: withCommon(extra, "", p.Comment),
	}
}

// subscriptionConnInfo renders the publisher's connection string, which
// only a superuser may read (pgmo masks its password), or names the foreign
// server the subscription connects through instead (19).
func subscriptionConnInfo(s *pgmo.Subscription) string {
	switch {
	case s.ForeignServer != "":
		return "Foreign server " + s.ForeignServer
	case s.ForeignServerOID != 0: // another database's
		return "Foreign server with OID " + strconv.FormatUint(uint64(s.ForeignServerOID), 10)
	case s.ConnInfoHidden:
		return "N/A (superuser only)"
	}
	return s.ConnInfo
}

// subscriptionRetention is retain_dead_tuples and what bounds it, as one value:
// "False", "True, for at most 1h0m0s", and "(stopped)" once
// the maximum was exceeded.
func subscriptionRetention(s *pgmo.Subscription) string {
	v := boolStr(s.RetainDeadTuples)
	if !s.RetainDeadTuples {
		return v
	}
	if s.MaxRetention > 0 {
		v += ", for at most " + s.MaxRetention.String()
	}
	if !s.RetentionActive {
		v += " (stopped)"
	}
	return v
}

// subscriptionReceiverTimeout is the subscription's wal_receiver_timeout, -1
// being the server's.
func subscriptionReceiverTimeout(s *pgmo.Subscription) string {
	if s.WALReceiverTimeout == "-1" {
		return "Server default"
	}
	return s.WALReceiverTimeout
}

func subscriptionDetail(s *pgmo.Subscription) *nodeDetail {
	extra := [][]string{
		{"Connection", subscriptionConnInfo(s)},
		{"Synchronous Commit", s.SynchronousCommit},
		{"Binary", boolStr(s.Binary)},
		{"Disable On Error", boolStr(s.DisableOnError)},
	}
	if s.SkipLSN != 0 {
		extra = append(extra, []string{"Skip LSN", s.SkipLSN.String()})
	}
	// 16's options; OriginFilter is "" before, where none of them exists.
	if s.OriginFilter != "" {
		extra = append(extra,
			[]string{"Origin", s.OriginFilter},
			[]string{"Password Required", boolStr(s.PasswordRequired)},
			[]string{"Run As Owner", boolStr(s.RunAsOwner)})
	}
	if s.Failover {
		extra = append(extra, []string{"Failover", boolStr(true)})
	}
	// 19's options; WALReceiverTimeout is "" before.
	if s.WALReceiverTimeout != "" {
		extra = append(extra,
			[]string{"Retain Dead Tuples", subscriptionRetention(s)},
			[]string{"WAL Receiver Timeout", subscriptionReceiverTimeout(s)})
	}
	slot := s.SlotName
	if slot == "" {
		slot = "NONE"
	}
	return &nodeDetail{
		cells: []string{s.Name, s.Owner, boolStr(s.Enabled), strings.Join(s.Publications, ", "), slot, s.Streaming, s.TwoPhaseState},
		extra: withCommon(extra, "", s.Comment),
	}
}
