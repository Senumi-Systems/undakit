package engine

import (
	"database/sql"

	"github.com/senumi-systems/undakit-engine/internal/api"
	"github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/payment"
)

// newPaymentService builds the per-site payment service: SQL store over the
// site database, with cash registered by default.
func newPaymentService(database *sql.DB, dialect db.Dialect) *payment.Service {
	return &payment.Service{
		Store:     &payment.SQLStore{DB: database, Dialect: dialect},
		Providers: payment.NewRegistry(),
	}
}

func init() { api.PaymentServiceFactory = newPaymentService }
