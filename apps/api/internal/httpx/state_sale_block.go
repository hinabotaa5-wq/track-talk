package httpx

import (
	"errors"
	"net/http"
	"strings"

	"github.com/hinata/track-talk/apps/api/internal/salestax"
)

const (
	salesTaxStateSuspended    = "sales_tax_state_suspended"
	healthDataStateSuspended  = "health_data_state_suspended"
	salesTaxStateUndetermined = "sales_tax_state_undetermined"
)

// A separate operator hold applies until the processor agreement or storage
// requirement is satisfied and the hold is lifted.
var healthDataSuspendedStates = map[string]bool{"CT": true, "NV": true, "WA": true}

type stateSaleBlock struct {
	errDetail
}

func (b *stateSaleBlock) Error() string { return b.Message }

func (b *stateSaleBlock) write(w http.ResponseWriter) {
	JSON(w, http.StatusUnprocessableEntity, errorBody{Error: b.errDetail})
}

// stateSaleBlockFor preserves the primary tax code for states with both
// holds and reports the individual reasons alongside it.
func stateSaleBlockFor(state string) *stateSaleBlock {
	state = strings.ToUpper(strings.TrimSpace(state))
	healthHold := healthDataSuspendedStates[state]
	taxErr := salestax.CheckSaleAllowed(state)
	switch {
	case errors.Is(taxErr, salestax.ErrStateSuspended) && healthHold:
		return &stateSaleBlock{errDetail{
			Code:    salesTaxStateSuspended,
			Message: "売上税と健康データ保護への対応が完了するまで、この州ではお申し込みいただけません。",
			Reasons: []string{salesTaxStateSuspended, healthDataStateSuspended},
		}}
	case healthHold:
		return &stateSaleBlock{errDetail{
			Code:    healthDataStateSuspended,
			Message: "健康データ保護への対応が完了するまで、この州ではお申し込みいただけません。",
			Reasons: []string{healthDataStateSuspended},
		}}
	case errors.Is(taxErr, salestax.ErrStateSuspended):
		return &stateSaleBlock{errDetail{
			Code:    salesTaxStateSuspended,
			Message: purchaseEligibilityMessages[salesTaxStateSuspended],
			Reasons: []string{salesTaxStateSuspended},
		}}
	case taxErr != nil:
		return &stateSaleBlock{errDetail{
			Code:    salesTaxStateUndetermined,
			Message: purchaseEligibilityMessages[salesTaxStateUndetermined],
			Reasons: []string{salesTaxStateUndetermined},
		}}
	default:
		return nil
	}
}
