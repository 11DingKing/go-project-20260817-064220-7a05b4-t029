// Package audit detects business anomalies in a computed snapshot: gold-price
// threshold breaches, inventory below the safety line, and new/old price
// inversions. Anomalies are reported, not fatal.
package audit

import (
	"fmt"
	"sort"

	"goldpricer/internal/model"
	"goldpricer/internal/pricing"
)

// Severity classifies how urgent an anomaly is.
type Severity string

const (
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
)

// Anomaly is a single detected issue.
type Anomaly struct {
	Code     string             `json:"code"`
	Severity Severity           `json:"severity"`
	StoreID  string             `json:"store_id,omitempty"`
	TierID   string             `json:"tier_id,omitempty"`
	Message  string             `json:"message"`
	Detail   map[string]float64 `json:"detail,omitempty"`
}

// Checker runs anomaly detection over a snapshot.
type Checker struct {
	price  model.GoldPriceParams
	engine pricing.Engine
}

// NewChecker builds a checker from a snapshot.
func NewChecker(snap model.Snapshot) Checker {
	return Checker{price: snap.Price.Price, engine: pricing.NewEngine(snap.Price)}
}

// CheckPrice reports anomalies when the benchmark is outside the configured thresholds.
func (c Checker) CheckPrice() []Anomaly {
	var out []Anomaly
	if c.price.Benchmark < c.price.MinThreshold {
		out = append(out, Anomaly{
			Code:     "PRICE_BELOW_THRESHOLD",
			Severity: SeverityCritical,
			Message:  fmt.Sprintf("benchmark %.2f below min threshold %.2f", c.price.Benchmark, c.price.MinThreshold),
			Detail: map[string]float64{
				"benchmark":     c.price.Benchmark,
				"min_threshold": c.price.MinThreshold,
			},
		})
	}
	if c.price.Benchmark > c.price.MaxThreshold {
		out = append(out, Anomaly{
			Code:     "PRICE_ABOVE_THRESHOLD",
			Severity: SeverityCritical,
			Message:  fmt.Sprintf("benchmark %.2f above max threshold %.2f", c.price.Benchmark, c.price.MaxThreshold),
			Detail: map[string]float64{
				"benchmark":     c.price.Benchmark,
				"max_threshold": c.price.MaxThreshold,
			},
		})
	}
	return out
}

// CheckInventory reports a per-store anomaly when total stock is below the safety line.
func (c Checker) CheckInventory(snap model.Snapshot) []Anomaly {
	var out []Anomaly
	for _, store := range snap.Stores {
		total := snap.TotalGramsForStore(store.ID)
		if total < store.SafetyLineGrams {
			out = append(out, Anomaly{
				Code:     "INVENTORY_BELOW_SAFETY",
				Severity: SeverityWarning,
				StoreID:  store.ID,
				Message:  fmt.Sprintf("store %s stock %.2fg below safety line %.2fg", store.ID, total, store.SafetyLineGrams),
				Detail: map[string]float64{
					"stock_grams":       total,
					"safety_line_grams": store.SafetyLineGrams,
				},
			})
		}
	}
	return out
}

// CheckInversions reports anomalies where the recycling price meets or exceeds
// the listed price for a store/tier (new/old price difference inverted).
func (c Checker) CheckInversions(snap model.Snapshot) []Anomaly {
	var out []Anomaly
	for _, store := range snap.Stores {
		for _, tier := range snap.Price.Tiers {
			if c.engine.Inverted(store, tier) {
				out = append(out, Anomaly{
					Code:     "PRICE_INVERSION",
					Severity: SeverityCritical,
					StoreID:  store.ID,
					TierID:   tier.ID,
					Message:  fmt.Sprintf("recycle price >= listed price for store %s tier %s", store.ID, tier.ID),
					Detail: map[string]float64{
						"recycle_per_gram": c.engine.RecyclePricePerGram(store),
						"listed_per_gram":  c.engine.ListedPricePerGram(store, tier),
					},
				})
			}
		}
	}
	return out
}

// CheckAll runs every check and returns a deterministically ordered list.
func (c Checker) CheckAll(snap model.Snapshot) []Anomaly {
	out := append([]Anomaly(nil), c.CheckPrice()...)
	out = append(out, c.CheckInventory(snap)...)
	out = append(out, c.CheckInversions(snap)...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Code != out[j].Code {
			return out[i].Code < out[j].Code
		}
		if out[i].StoreID != out[j].StoreID {
			return out[i].StoreID < out[j].StoreID
		}
		return out[i].TierID < out[j].TierID
	})
	return out
}
