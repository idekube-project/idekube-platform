package plugin

import (
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"
)

// NewInvokerFactoryAt is NewInvokerFactory with the breaker's clock replaced.
func NewInvokerFactoryAt(registerer prometheus.Registerer, tracerProvider trace.TracerProvider, logger *slog.Logger, options InvokerOptions, now func() time.Time) (InvokerFactory, error) {
	return newInvokerFactory(registerer, tracerProvider, logger, options, now)
}
