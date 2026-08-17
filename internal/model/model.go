// Package model defines the domain types, validation rules and typed errors
// for the gold-pricing tool. It is the shared vocabulary used by every other
// internal package.
package model

import (
	"fmt"
	"strings"
)

// Role identifies an operator's permission level.
type Role string

const (
	RoleCashier    Role = "cashier"
	RoleConsultant Role = "consultant"
)

// Valid reports whether r is a known role.
func (r Role) Valid() bool {
	return r == RoleCashier || r == RoleConsultant
}

// Operation is an action a role may attempt on the tool.
type Operation string

const (
	OpReadPrice  Operation = "read_price"
	OpAdjustGift Operation = "adjust_gift"
	OpCompute    Operation = "compute"
	OpRollback   Operation = "rollback"
)

// ErrorKind classifies a failure so the CLI can map it to a stable exit code.
type ErrorKind int

const (
	KindInvalidParam ErrorKind = iota + 1
	KindDataOutOfBounds
	KindCalculationFailed
)

// String renders the kind for diagnostics.
func (k ErrorKind) String() string {
	switch k {
	case KindInvalidParam:
		return "invalid_param"
	case KindDataOutOfBounds:
		return "data_out_of_bounds"
	case KindCalculationFailed:
		return "calculation_failed"
	default:
		return "unknown"
	}
}

// Error is a typed error carrying a classification, an operation context and an
// optional wrapped cause.
type Error struct {
	Kind ErrorKind
	Op   string
	Msg  string
	Err  error
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	s := fmt.Sprintf("%s: %s: %s", e.Kind, e.Op, e.Msg)
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

// Unwrap exposes the wrapped cause for errors.Is / errors.As.
func (e *Error) Unwrap() error { return e.Err }

// NewError builds a classified error.
func NewError(kind ErrorKind, op, msg string) *Error {
	return &Error{Kind: kind, Op: op, Msg: msg}
}

// WrapError builds a classified error that wraps an existing cause.
func WrapError(kind ErrorKind, op string, err error) *Error {
	return &Error{Kind: kind, Op: op, Msg: err.Error(), Err: err}
}

// WeightTier defines a bracket of gold jewelry by weight range.
type WeightTier struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	MinGrams       float64 `json:"min_grams"`
	MaxGrams       float64 `json:"max_grams"`
	MarkupPerGram  float64 `json:"markup_per_gram"`
	WorkFeePerGram float64 `json:"work_fee_per_gram"`
	LossRate       float64 `json:"loss_rate"`
}

// Validate checks structural and range constraints for the tier.
func (t WeightTier) Validate() error {
	if strings.TrimSpace(t.ID) == "" {
		return NewError(KindInvalidParam, "tier.validate", "tier id is empty")
	}
	if t.MinGrams < 0 || t.MaxGrams <= 0 {
		return NewError(KindDataOutOfBounds, "tier.validate", "tier weight bounds must be positive")
	}
	if t.MaxGrams <= t.MinGrams {
		return NewError(KindDataOutOfBounds, "tier.validate", "tier max_grams must exceed min_grams")
	}
	if t.MarkupPerGram < 0 {
		return NewError(KindDataOutOfBounds, "tier.validate", "tier markup must be non-negative")
	}
	if t.WorkFeePerGram < 0 {
		return NewError(KindDataOutOfBounds, "tier.validate", "tier work fee must be non-negative")
	}
	if t.LossRate < 0 || t.LossRate >= 1 {
		return NewError(KindDataOutOfBounds, "tier.validate", "tier loss_rate must be in [0,1)")
	}
	return nil
}

// Contains reports whether a weight falls in this tier [MinGrams, MaxGrams).
func (t WeightTier) Contains(weight float64) bool {
	return weight >= t.MinGrams && weight < t.MaxGrams
}

// RepresentativeGrams returns a sample weight (midpoint) for the tier.
func (t WeightTier) RepresentativeGrams() float64 {
	return (t.MinGrams + t.MaxGrams) / 2
}

// TaxPolicy describes the gold tax regime for the day.
type TaxPolicy struct {
	Name            string  `json:"name"`
	VATRate         float64 `json:"vat_rate"`
	ConsumptionRate float64 `json:"consumption_rate"`
}

// Validate checks the tax rates are sensible fractions.
func (p TaxPolicy) Validate() error {
	if p.VATRate < 0 || p.VATRate > 1 {
		return NewError(KindDataOutOfBounds, "tax.validate", "vat_rate must be in [0,1]")
	}
	if p.ConsumptionRate < 0 || p.ConsumptionRate > 1 {
		return NewError(KindDataOutOfBounds, "tax.validate", "consumption_rate must be in [0,1]")
	}
	return nil
}

// CombinedRate returns the sum of applicable tax rates.
func (p TaxPolicy) CombinedRate() float64 {
	return p.VATRate + p.ConsumptionRate
}

// GoldPriceParams holds the daily international benchmark and anomaly thresholds.
type GoldPriceParams struct {
	Benchmark    float64 `json:"benchmark"`
	RecycleCoeff float64 `json:"recycle_coeff"`
	MinThreshold float64 `json:"min_threshold"`
	MaxThreshold float64 `json:"max_threshold"`
}

// Validate checks the benchmark and thresholds.
func (g GoldPriceParams) Validate() error {
	if g.Benchmark <= 0 {
		return NewError(KindDataOutOfBounds, "price.validate", "benchmark must be positive")
	}
	if g.RecycleCoeff <= 0 || g.RecycleCoeff > 1 {
		return NewError(KindDataOutOfBounds, "price.validate", "recycle_coeff must be in (0,1]")
	}
	if g.MinThreshold < 0 || g.MaxThreshold <= 0 {
		return NewError(KindDataOutOfBounds, "price.validate", "thresholds must be non-negative / positive")
	}
	if g.MaxThreshold <= g.MinThreshold {
		return NewError(KindDataOutOfBounds, "price.validate", "max_threshold must exceed min_threshold")
	}
	return nil
}

// TaxPerGram returns the per-gram tax at the given combined rate.
func (g GoldPriceParams) TaxPerGram(rate float64) float64 {
	return g.Benchmark * rate
}

// StoreConfig describes a single chain store.
type StoreConfig struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	FloatingCoeff    float64 `json:"floating_coeff"`
	RecycleCoeff     float64 `json:"recycle_coeff"`
	SafetyLineGrams  float64 `json:"safety_line_grams"`
	GiftAllowance    float64 `json:"gift_allowance"`
	MaxGiftAllowance float64 `json:"max_gift_allowance"`
}

// Validate checks store fields.
func (s StoreConfig) Validate() error {
	if strings.TrimSpace(s.ID) == "" {
		return NewError(KindInvalidParam, "store.validate", "store id is empty")
	}
	if s.FloatingCoeff <= 0 || s.FloatingCoeff > 3 {
		return NewError(KindDataOutOfBounds, "store.validate", "floating_coeff must be in (0,3]")
	}
	if s.RecycleCoeff < 0 || s.RecycleCoeff > 1 {
		return NewError(KindDataOutOfBounds, "store.validate", "recycle_coeff must be in [0,1] (0 means use global)")
	}
	if s.SafetyLineGrams < 0 {
		return NewError(KindDataOutOfBounds, "store.validate", "safety_line_grams must be non-negative")
	}
	if s.GiftAllowance < 0 || s.MaxGiftAllowance < 0 {
		return NewError(KindDataOutOfBounds, "store.validate", "gift allowances must be non-negative")
	}
	if s.GiftAllowance > s.MaxGiftAllowance {
		return NewError(KindDataOutOfBounds, "store.validate", "gift_allowance exceeds max_gift_allowance")
	}
	return nil
}

// EffectiveRecycleCoeff returns the store-specific coefficient or the global fallback.
func (s StoreConfig) EffectiveRecycleCoeff(global float64) float64 {
	if s.RecycleCoeff > 0 {
		return s.RecycleCoeff
	}
	return global
}

// InventoryItem records a store's stock for one tier.
type InventoryItem struct {
	StoreID string  `json:"store_id"`
	TierID  string  `json:"tier_id"`
	Grams   float64 `json:"grams"`
}

// Validate checks the inventory item.
func (i InventoryItem) Validate() error {
	if strings.TrimSpace(i.StoreID) == "" || strings.TrimSpace(i.TierID) == "" {
		return NewError(KindInvalidParam, "inventory.validate", "store_id and tier_id are required")
	}
	if i.Grams < 0 {
		return NewError(KindDataOutOfBounds, "inventory.validate", "grams must be non-negative")
	}
	return nil
}

// PriceConfig bundles the daily policy inputs (price, tax, tiers).
type PriceConfig struct {
	Price GoldPriceParams `json:"price"`
	Tax   TaxPolicy       `json:"tax"`
	Tiers []WeightTier    `json:"tiers"`
}

// Validate checks the price config.
func (c PriceConfig) Validate() error {
	if err := c.Price.Validate(); err != nil {
		return err
	}
	if err := c.Tax.Validate(); err != nil {
		return err
	}
	if len(c.Tiers) == 0 {
		return NewError(KindInvalidParam, "priceconfig.validate", "at least one weight tier is required")
	}
	seen := make(map[string]bool, len(c.Tiers))
	for i := range c.Tiers {
		if err := c.Tiers[i].Validate(); err != nil {
			return err
		}
		if seen[c.Tiers[i].ID] {
			return NewError(KindInvalidParam, "priceconfig.validate", "duplicate tier id: "+c.Tiers[i].ID)
		}
		seen[c.Tiers[i].ID] = true
	}
	return nil
}

// TierByID looks up a tier by id.
func (c PriceConfig) TierByID(id string) (WeightTier, bool) {
	for _, t := range c.Tiers {
		if t.ID == id {
			return t, true
		}
	}
	return WeightTier{}, false
}

// Snapshot is the fully assembled, cross-validated input for a run.
type Snapshot struct {
	Price     PriceConfig     `json:"price_config"`
	Stores    []StoreConfig   `json:"stores"`
	Inventory []InventoryItem `json:"inventory"`
}

// Validate runs per-entity validation plus referential integrity checks.
func (s Snapshot) Validate() error {
	if err := s.Price.Validate(); err != nil {
		return err
	}
	if len(s.Stores) == 0 {
		return NewError(KindInvalidParam, "snapshot.validate", "at least one store is required")
	}
	storeIDs := make(map[string]bool, len(s.Stores))
	for i := range s.Stores {
		if err := s.Stores[i].Validate(); err != nil {
			return err
		}
		if storeIDs[s.Stores[i].ID] {
			return NewError(KindInvalidParam, "snapshot.validate", "duplicate store id: "+s.Stores[i].ID)
		}
		storeIDs[s.Stores[i].ID] = true
	}
	for i := range s.Inventory {
		if err := s.Inventory[i].Validate(); err != nil {
			return err
		}
		if !storeIDs[s.Inventory[i].StoreID] {
			return NewError(KindDataOutOfBounds, "snapshot.validate",
				"inventory references unknown store: "+s.Inventory[i].StoreID)
		}
		if _, ok := s.Price.TierByID(s.Inventory[i].TierID); !ok {
			return NewError(KindDataOutOfBounds, "snapshot.validate",
				"inventory references unknown tier: "+s.Inventory[i].TierID)
		}
	}
	return nil
}

// StoreByID looks up a store config by id.
func (s Snapshot) StoreByID(id string) (StoreConfig, bool) {
	for _, st := range s.Stores {
		if st.ID == id {
			return st, true
		}
	}
	return StoreConfig{}, false
}

// TotalGramsForStore sums inventory grams for a store.
func (s Snapshot) TotalGramsForStore(storeID string) float64 {
	var total float64
	for _, it := range s.Inventory {
		if it.StoreID == storeID {
			total += it.Grams
		}
	}
	return total
}
