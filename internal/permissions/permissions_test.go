package permissions

import (
	"errors"
	"testing"

	"goldpricer/internal/model"
)

func TestPolicy_Authorise(t *testing.T) {
	p := NewPolicy()
	cases := []struct {
		role model.Role
		op   model.Operation
		ok   bool
	}{
		{model.RoleCashier, model.OpReadPrice, true},
		{model.RoleConsultant, model.OpReadPrice, true},
		{model.RoleCashier, model.OpAdjustGift, false},
		{model.RoleConsultant, model.OpAdjustGift, true},
		{model.RoleCashier, model.OpCompute, false},
		{model.RoleConsultant, model.OpCompute, true},
		{model.RoleConsultant, model.OpRollback, true},
		{"bogus", model.OpReadPrice, false},
	}
	for _, c := range cases {
		err := p.Authorise(c.role, c.op)
		if c.ok && err != nil {
			t.Errorf("role %s op %s: expected ok, got %v", c.role, c.op, err)
		}
		if !c.ok && err == nil {
			t.Errorf("role %s op %s: expected denied, got ok", c.role, c.op)
		}
	}
}

func TestPolicy_CanChangeBasePrice(t *testing.T) {
	p := NewPolicy()
	for _, r := range []model.Role{model.RoleCashier, model.RoleConsultant} {
		if p.CanChangeBasePrice(r) {
			t.Errorf("role %s must not be able to change base price", r)
		}
	}
}

func TestPolicy_AdjustGift(t *testing.T) {
	p := NewPolicy()
	store := model.StoreConfig{ID: "s1", MaxGiftAllowance: 200}

	// consultant may adjust within bounds
	got, err := p.AdjustGift(store, model.RoleConsultant, 120)
	if err != nil || got != 120 {
		t.Fatalf("consultant adjust to 120: got %v err %v", got, err)
	}

	// cashier may not adjust
	if _, err := p.AdjustGift(store, model.RoleCashier, 120); err == nil {
		t.Fatal("cashier must not adjust gift")
	}

	// out of bounds (too high)
	var e *model.Error
	if _, err := p.AdjustGift(store, model.RoleConsultant, 300); !errors.As(err, &e) || e.Kind != model.KindDataOutOfBounds {
		t.Fatalf("expected data_out_of_bounds for too-high gift, got %v", err)
	}

	// negative
	if _, err := p.AdjustGift(store, model.RoleConsultant, -1); !errors.As(err, &e) || e.Kind != model.KindDataOutOfBounds {
		t.Fatalf("expected data_out_of_bounds for negative gift, got %v", err)
	}

	// boundary: max is allowed, zero is allowed
	if _, err := p.AdjustGift(store, model.RoleConsultant, 200); err != nil {
		t.Fatalf("max gift should be allowed, got %v", err)
	}
	if _, err := p.AdjustGift(store, model.RoleConsultant, 0); err != nil {
		t.Fatalf("zero gift should be allowed, got %v", err)
	}
}
