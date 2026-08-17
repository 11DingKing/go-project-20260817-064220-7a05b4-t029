// Package compute orchestrates the full pricing pipeline: it loads nothing
// itself (callers pass a validated snapshot), computes prices concurrently
// while honouring context cancellation, runs anomaly detection, commits the
// result atomically to the state store and writes display copies. Re-running
// with identical inputs is idempotent.
package compute

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"goldpricer/internal/audit"
	"goldpricer/internal/input"
	"goldpricer/internal/model"
	"goldpricer/internal/output"
	"goldpricer/internal/pricing"
	"goldpricer/internal/state"
)

// Options configures a run.
type Options struct {
	StateDir string
	OutDir   string
	Now      func() time.Time
}

// Result is the outcome of a run.
type Result struct {
	Version       string
	Idempotent    bool
	PriceList     output.PriceList
	Anomalies     []audit.Anomaly
	Replenishment []output.Replenishment
}

// Run executes the full pipeline. On any failure the state store is left
// untouched (the previous active version remains current), which is the
// effective rollback to the last good price list.
func Run(ctx context.Context, snap model.Snapshot, opts Options) (*Result, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if err := ctx.Err(); err != nil {
		return nil, model.WrapError(model.KindCalculationFailed, "compute.run", err)
	}

	hash, err := input.SnapshotHash(snap)
	if err != nil {
		return nil, err
	}

	mgr := state.NewManager(opts.StateDir).WithClock(opts.Now)

	// Idempotency: identical inputs already have an active committed version.
	if v, ok := mgr.IdempotentVersion(hash); ok {
		pl, anomalies, repl, err := readBundle(mgr, v)
		if err != nil {
			return nil, err
		}
		return &Result{
			Version:       v,
			Idempotent:    true,
			PriceList:     pl,
			Anomalies:     anomalies,
			Replenishment: repl,
		}, nil
	}

	version, err := mgr.NextVersion()
	if err != nil {
		return nil, err
	}

	eng := pricing.NewEngine(snap.Price)
	rows, repl, err := computeBatch(ctx, snap, eng)
	if err != nil {
		// Nothing committed: the previous current version stays active.
		return nil, err
	}

	anomalies := audit.NewChecker(snap).CheckAll(snap)
	sort.SliceStable(anomalies, func(i, j int) bool {
		if anomalies[i].Code != anomalies[j].Code {
			return anomalies[i].Code < anomalies[j].Code
		}
		if anomalies[i].StoreID != anomalies[j].StoreID {
			return anomalies[i].StoreID < anomalies[j].StoreID
		}
		return anomalies[i].TierID < anomalies[j].TierID
	})

	generatedAt := opts.Now().UTC().Format(time.RFC3339)
	bundle := output.Assemble(version, generatedAt, eng.Benchmark(), snap.Price.Tax.CombinedRate(), rows, repl)

	plBytes, err := output.MarshalPriceList(bundle.PriceList)
	if err != nil {
		return nil, model.WrapError(model.KindCalculationFailed, "compute.marshal", err)
	}
	anBytes, err := output.MarshalAnomalies(output.AnomalyList{Version: version, Anomalies: anomalies})
	if err != nil {
		return nil, model.WrapError(model.KindCalculationFailed, "compute.marshal", err)
	}
	rpBytes, err := output.MarshalReplenishment(bundle.Replenishment)
	if err != nil {
		return nil, model.WrapError(model.KindCalculationFailed, "compute.marshal", err)
	}

	if err := mgr.Commit(version, hash, plBytes, anBytes, rpBytes); err != nil {
		return nil, err
	}

	if opts.OutDir != "" {
		if err := output.WriteFiles(opts.OutDir, bundle, anomalies); err != nil {
			return nil, model.WrapError(model.KindCalculationFailed, "compute.write", err)
		}
	}

	return &Result{
		Version:       version,
		Idempotent:    false,
		PriceList:     bundle.PriceList,
		Anomalies:     anomalies,
		Replenishment: bundle.Replenishment,
	}, nil
}

// computeBatch computes per-store price rows concurrently. Each goroutine writes
// to a distinct slice slot so there are no data races on results; the first
// error (including context cancellation) is recorded and aborts remaining work.
func computeBatch(ctx context.Context, snap model.Snapshot, eng pricing.Engine) ([]output.PriceRow, []output.Replenishment, error) {
	n := len(snap.Stores)
	rowsPerStore := make([][]output.PriceRow, n)
	replPerStore := make([]output.Replenishment, n)

	var (
		mu       sync.Mutex
		firstErr error
	)
	setErr := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
	}

	var wg sync.WaitGroup
	for i := range snap.Stores {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := ctx.Err(); err != nil {
				setErr(model.WrapError(model.KindCalculationFailed, "compute.batch", err))
				return
			}
			mu.Lock()
			failed := firstErr != nil
			mu.Unlock()
			if failed {
				return
			}
			store := snap.Stores[i]
			rows := make([]output.PriceRow, 0, len(snap.Price.Tiers))
			for _, tier := range snap.Price.Tiers {
				if err := ctx.Err(); err != nil {
					setErr(model.WrapError(model.KindCalculationFailed, "compute.batch", err))
					return
				}
				rows = append(rows, output.MakeRow(store, tier, eng))
			}
			rowsPerStore[i] = rows
			replPerStore[i] = output.MakeReplenishment(snap, store)
		}(i)
	}
	wg.Wait()

	if firstErr != nil {
		return nil, nil, firstErr
	}

	allRows := make([]output.PriceRow, 0, n*len(snap.Price.Tiers))
	for _, rs := range rowsPerStore {
		allRows = append(allRows, rs...)
	}
	allRepl := make([]output.Replenishment, 0, n)
	allRepl = append(allRepl, replPerStore...)
	return allRows, allRepl, nil
}

// readBundle decodes a committed version's stored files.
func readBundle(mgr *state.Manager, version string) (output.PriceList, []audit.Anomaly, []output.Replenishment, error) {
	plBytes, anBytes, rpBytes, err := mgr.ReadVersionFiles(version)
	if err != nil {
		return output.PriceList{}, nil, nil, err
	}
	var pl output.PriceList
	if err := json.Unmarshal(plBytes, &pl); err != nil {
		return output.PriceList{}, nil, nil, model.WrapError(model.KindCalculationFailed, "compute.read", err)
	}
	var an output.AnomalyList
	if err := json.Unmarshal(anBytes, &an); err != nil {
		return output.PriceList{}, nil, nil, model.WrapError(model.KindCalculationFailed, "compute.read", err)
	}
	var repl []output.Replenishment
	if err := json.Unmarshal(rpBytes, &repl); err != nil {
		return output.PriceList{}, nil, nil, model.WrapError(model.KindCalculationFailed, "compute.read", err)
	}
	return pl, an.Anomalies, repl, nil
}
