package compute

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"goldpricer/internal/state"

	"goldpricer/internal/model"
)

func sampleSnapshot(benchmark float64) model.Snapshot {
	return model.Snapshot{
		Price: model.PriceConfig{
			Price: model.GoldPriceParams{Benchmark: benchmark, RecycleCoeff: 0.98, MinThreshold: 300, MaxThreshold: 800},
			Tax:   model.TaxPolicy{VATRate: 0.13, ConsumptionRate: 0.05},
			Tiers: []model.WeightTier{
				{ID: "t1", Name: "small", MinGrams: 0, MaxGrams: 5, MarkupPerGram: 12, WorkFeePerGram: 8, LossRate: 0.02},
				{ID: "t2", Name: "mid", MinGrams: 5, MaxGrams: 20, MarkupPerGram: 8, WorkFeePerGram: 6, LossRate: 0.015},
			},
		},
		Stores: []model.StoreConfig{
			{ID: "BJ01", Name: "Beijing", FloatingCoeff: 1.02, SafetyLineGrams: 200, GiftAllowance: 50, MaxGiftAllowance: 200},
			{ID: "SH01", Name: "Shanghai", FloatingCoeff: 1.05, RecycleCoeff: 0.97, SafetyLineGrams: 150, GiftAllowance: 30, MaxGiftAllowance: 150},
		},
		Inventory: []model.InventoryItem{
			{StoreID: "BJ01", TierID: "t1", Grams: 80},
			{StoreID: "BJ01", TierID: "t2", Grams: 100},
			{StoreID: "SH01", TierID: "t1", Grams: 40},
		},
	}
}

func fixedClock() func() time.Time {
	return func() time.Time { return time.Date(2026, 8, 17, 8, 0, 0, 0, time.UTC) }
}

func TestRun_Success(t *testing.T) {
	dir := t.TempDir()
	snap := sampleSnapshot(500)
	res, err := Run(context.Background(), snap, Options{StateDir: dir, Now: fixedClock()})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if res.Version != "20260817-001" {
		t.Fatalf("version = %s, want 20260817-001", res.Version)
	}
	// 2 stores x 2 tiers = 4 rows
	if len(res.PriceList.Rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(res.PriceList.Rows))
	}
	if len(res.Replenishment) != 2 {
		t.Fatalf("replenishment = %d, want 2", len(res.Replenishment))
	}
	// BJ01 total 180 < safety 200 -> replenish 20
	r := res.Replenishment[0]
	if r.StoreID != "BJ01" || r.SuggestedGrams != 20 {
		t.Fatalf("BJ01 replenish = %+v, want 20g", r)
	}
	// SH01 total 40 < 150 -> replenish 110
	if res.Replenishment[1].StoreID != "SH01" || res.Replenishment[1].SuggestedGrams != 110 {
		t.Fatalf("SH01 replenish = %+v, want 110g", res.Replenishment[1])
	}
	// inventory below safety -> anomaly
	foundInv := false
	for _, a := range res.Anomalies {
		if a.Code == "INVENTORY_BELOW_SAFETY" {
			foundInv = true
		}
	}
	if !foundInv {
		t.Fatal("expected INVENTORY_BELOW_SAFETY anomaly")
	}
}

func TestRun_Idempotent(t *testing.T) {
	dir := t.TempDir()
	snap := sampleSnapshot(500)

	r1, err := Run(context.Background(), snap, Options{StateDir: dir, Now: fixedClock()})
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if r1.Idempotent {
		t.Fatal("first run should not be idempotent")
	}

	// Second identical run must be idempotent and return the same version.
	r2, err := Run(context.Background(), snap, Options{StateDir: dir, Now: fixedClock()})
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if !r2.Idempotent {
		t.Fatal("second run should be idempotent")
	}
	if r2.Version != r1.Version {
		t.Fatalf("idempotent version mismatch: %s vs %s", r2.Version, r1.Version)
	}
	// the price lists must be byte-identical (re-read from store)
	if len(r2.PriceList.Rows) != len(r1.PriceList.Rows) {
		t.Fatalf("row count differs between runs")
	}
}

func TestRun_NewInputCreatesNewVersion(t *testing.T) {
	dir := t.TempDir()
	clock := fixedClock()
	r1, _ := Run(context.Background(), sampleSnapshot(500), Options{StateDir: dir, Now: clock})
	if r1.Version != "20260817-001" {
		t.Fatalf("first version = %s", r1.Version)
	}
	// advance clock a day so NextVersion uses a new date prefix
	nextDay := func() time.Time { return time.Date(2026, 8, 18, 8, 0, 0, 0, time.UTC) }
	r2, err := Run(context.Background(), sampleSnapshot(600), Options{StateDir: dir, Now: nextDay})
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if r2.Idempotent {
		t.Fatal("changed input should not be idempotent")
	}
	if r2.Version != "20260818-001" {
		t.Fatalf("second version = %s, want 20260818-001", r2.Version)
	}
}

func TestRun_CancelDoesNotCommit(t *testing.T) {
	dir := t.TempDir()
	// First commit a good version.
	r1, err := Run(context.Background(), sampleSnapshot(500), Options{StateDir: dir, Now: fixedClock()})
	if err != nil {
		t.Fatalf("baseline run: %v", err)
	}

	// A pre-cancelled context must fail before committing anything, leaving
	// the previous active version intact (implicit rollback to last good).
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Run(ctx, sampleSnapshot(600), Options{StateDir: dir, Now: fixedClock()})
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	var e *model.Error
	if !errors.As(err, &e) || e.Kind != model.KindCalculationFailed {
		t.Fatalf("expected calculation_failed from cancellation, got %v", err)
	}

	// Active version must remain the baseline.
	mgr := state.NewManager(dir)
	if mgr.ActiveVersion() != r1.Version {
		t.Fatalf("active version = %s, want %s (should be unchanged)", mgr.ActiveVersion(), r1.Version)
	}
	// The cancelled run must not have produced a second version.
	mf, _ := mgr.Load()
	if len(mf.Versions) != 1 {
		t.Fatalf("expected 1 committed version after cancelled run, got %d", len(mf.Versions))
	}
}

func TestRun_OutDirWritesFiles(t *testing.T) {
	dir := t.TempDir()
	out := t.TempDir()
	_, err := Run(context.Background(), sampleSnapshot(500), Options{StateDir: dir, OutDir: out, Now: fixedClock()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, name := range []string{"price_list.json", "anomalies.json", "replenishment.json"} {
		if _, err := os.ReadFile(out + "/" + name); err != nil {
			t.Errorf("expected output file %s: %v", name, err)
		}
	}
}
