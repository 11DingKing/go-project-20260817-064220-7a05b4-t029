package model

import (
	"errors"
	"strings"
	"testing"
)

func TestWeightTier_Validate(t *testing.T) {
	cases := []struct {
		name    string
		tier    WeightTier
		wantErr ErrorKind
	}{
		{"valid", WeightTier{ID: "t1", MinGrams: 0, MaxGrams: 10, MarkupPerGram: 5, WorkFeePerGram: 8, LossRate: 0.02}, 0},
		{"empty id", WeightTier{ID: " ", MinGrams: 0, MaxGrams: 10}, KindInvalidParam},
		{"max le min", WeightTier{ID: "t1", MinGrams: 5, MaxGrams: 5}, KindDataOutOfBounds},
		{"neg markup", WeightTier{ID: "t1", MinGrams: 0, MaxGrams: 10, MarkupPerGram: -1}, KindDataOutOfBounds},
		{"loss too high", WeightTier{ID: "t1", MinGrams: 0, MaxGrams: 10, LossRate: 1.5}, KindDataOutOfBounds},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.tier.Validate()
			if c.wantErr == 0 {
				if err != nil {
					t.Fatalf("expected nil, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error kind %d, got nil", c.wantErr)
			}
			var e *Error
			if !errors.As(err, &e) || e.Kind != c.wantErr {
				t.Fatalf("expected kind %d, got %v", c.wantErr, err)
			}
		})
	}
}

func TestWeightTier_Contains(t *testing.T) {
	tier := WeightTier{ID: "t1", MinGrams: 5, MaxGrams: 20}
	if !tier.Contains(5) {
		t.Error("min should be inclusive")
	}
	if tier.Contains(20) {
		t.Error("max should be exclusive")
	}
	if tier.Contains(4.99) {
		t.Error("below min should not contain")
	}
}

func TestTaxPolicy_CombinedRate(t *testing.T) {
	p := TaxPolicy{VATRate: 0.13, ConsumptionRate: 0.05}
	if got := p.CombinedRate(); got != 0.18 {
		t.Fatalf("combined rate = %v, want 0.18", got)
	}
}

func TestGoldPriceParams_Validate(t *testing.T) {
	g := GoldPriceParams{Benchmark: 500, RecycleCoeff: 0.98, MinThreshold: 300, MaxThreshold: 800}
	if err := g.Validate(); err != nil {
		t.Fatalf("valid params rejected: %v", err)
	}
	bad := GoldPriceParams{Benchmark: -1, RecycleCoeff: 0.98, MinThreshold: 1, MaxThreshold: 2}
	var e *Error
	if err := bad.Validate(); !errors.As(err, &e) || e.Kind != KindDataOutOfBounds {
		t.Fatalf("expected data out of bounds, got %v", err)
	}
	inverted := GoldPriceParams{Benchmark: 500, RecycleCoeff: 0.98, MinThreshold: 900, MaxThreshold: 800}
	if err := inverted.Validate(); !errors.As(err, &e) || e.Kind != KindDataOutOfBounds {
		t.Fatalf("expected data out of bounds for inverted thresholds, got %v", err)
	}
}

func TestStoreConfig_EffectiveRecycleCoeff(t *testing.T) {
	s := StoreConfig{ID: "s1", RecycleCoeff: 0}
	if got := s.EffectiveRecycleCoeff(0.97); got != 0.97 {
		t.Fatalf("expected global fallback 0.97, got %v", got)
	}
	s.RecycleCoeff = 0.95
	if got := s.EffectiveRecycleCoeff(0.97); got != 0.95 {
		t.Fatalf("expected store override 0.95, got %v", got)
	}
}

func TestSnapshot_Validate_Referential(t *testing.T) {
	snap := Snapshot{
		Price: PriceConfig{
			Price: GoldPriceParams{Benchmark: 500, RecycleCoeff: 0.98, MinThreshold: 300, MaxThreshold: 800},
			Tax:   TaxPolicy{VATRate: 0.13, ConsumptionRate: 0.05},
			Tiers: []WeightTier{{ID: "t1", MinGrams: 0, MaxGrams: 10, LossRate: 0.02}},
		},
		Stores:    []StoreConfig{{ID: "s1", FloatingCoeff: 1.02, MaxGiftAllowance: 100}},
		Inventory: []InventoryItem{{StoreID: "s1", TierID: "t1", Grams: 50}},
	}
	if err := snap.Validate(); err != nil {
		t.Fatalf("valid snapshot rejected: %v", err)
	}

	// unknown store reference
	bad := snap
	bad.Inventory = []InventoryItem{{StoreID: "ghost", TierID: "t1", Grams: 10}}
	var e *Error
	if err := bad.Validate(); !errors.As(err, &e) || e.Kind != KindDataOutOfBounds {
		t.Fatalf("expected data out of bounds for unknown store, got %v", err)
	}

	// unknown tier reference
	bad2 := snap
	bad2.Inventory = []InventoryItem{{StoreID: "s1", TierID: "ghost", Grams: 10}}
	if err := bad2.Validate(); !errors.As(err, &e) || e.Kind != KindDataOutOfBounds {
		t.Fatalf("expected data out of bounds for unknown tier, got %v", err)
	}
}

func TestError_KindString(t *testing.T) {
	for k, want := range map[ErrorKind]string{
		KindInvalidParam:      "invalid_param",
		KindDataOutOfBounds:   "data_out_of_bounds",
		KindCalculationFailed: "calculation_failed",
	} {
		if got := k.String(); got != want {
			t.Errorf("kind %d string = %q, want %q", k, got, want)
		}
	}
	if got := ErrorKind(99).String(); got != "unknown" {
		t.Errorf("unknown kind string = %q, want unknown", got)
	}
}

func TestError_WrapAndUnwrap(t *testing.T) {
	cause := errors.New("disk full")
	wrapped := WrapError(KindCalculationFailed, "op.x", cause)
	if !errors.Is(wrapped, cause) {
		t.Fatal("wrapped error should unwrap to cause")
	}
	if !strings.Contains(wrapped.Error(), "op.x") || !strings.Contains(wrapped.Error(), "calculation_failed") {
		t.Fatalf("unexpected error text: %s", wrapped.Error())
	}
}

func TestSnapshot_TotalGramsForStore(t *testing.T) {
	snap := Snapshot{
		Stores: []StoreConfig{{ID: "s1"}},
		Inventory: []InventoryItem{
			{StoreID: "s1", TierID: "t1", Grams: 30},
			{StoreID: "s1", TierID: "t2", Grams: 20},
			{StoreID: "s2", TierID: "t1", Grams: 100},
		},
	}
	if got := snap.TotalGramsForStore("s1"); got != 50 {
		t.Fatalf("s1 total = %v, want 50", got)
	}
	if got := snap.TotalGramsForStore("s2"); got != 100 {
		t.Fatalf("s2 total = %v, want 100", got)
	}
}
