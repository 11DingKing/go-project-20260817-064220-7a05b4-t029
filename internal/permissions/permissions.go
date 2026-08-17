// Package permissions enforces the cashier/consultant role split: cashiers may
// only read frozen prices, consultants may adjust gift allowances but may never
// change the per-gram base price.
package permissions

import "goldpricer/internal/model"

// Policy is the role authorisation ruleset.
type Policy struct{}

// NewPolicy returns a policy.
func NewPolicy() Policy { return Policy{} }

// Can reports whether role may perform op.
func (Policy) Can(role model.Role, op model.Operation) bool {
	switch op {
	case model.OpReadPrice:
		return role == model.RoleCashier || role == model.RoleConsultant
	case model.OpAdjustGift, model.OpCompute, model.OpRollback:
		return role == model.RoleConsultant
	}
	return false
}

// Authorise returns an error if role cannot perform op.
func (p Policy) Authorise(role model.Role, op model.Operation) error {
	if !role.Valid() {
		return model.NewError(model.KindInvalidParam, "permissions.authorise", "unknown role")
	}
	if !p.Can(role, op) {
		return model.NewError(model.KindInvalidParam, "permissions.authorise",
			"role "+string(role)+" may not perform "+string(op))
	}
	return nil
}

// CanChangeBasePrice is always false: the per-gram base price is frozen and
// cannot be edited by any role.
func (Policy) CanChangeBasePrice(model.Role) bool { return false }

// AdjustGift validates a gift-allowance change for a store. Only the consultant
// role may adjust, and only within [0, MaxGiftAllowance].
func (p Policy) AdjustGift(store model.StoreConfig, role model.Role, amount float64) (float64, error) {
	if err := p.Authorise(role, model.OpAdjustGift); err != nil {
		return 0, err
	}
	if amount < 0 || amount > store.MaxGiftAllowance {
		return 0, model.NewError(model.KindDataOutOfBounds, "permissions.adjust_gift",
			"gift allowance must be in [0, max_gift_allowance]")
	}
	return amount, nil
}
