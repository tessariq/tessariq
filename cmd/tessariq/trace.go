package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/tessariq/tessariq/internal/runner"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

func tracedCommand(cmd *cobra.Command) *cobra.Command {
	run := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		endpoint := os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")
		if endpoint == "" ||
			strings.EqualFold(os.Getenv("OTEL_SDK_DISABLED"), "true") ||
			strings.EqualFold(os.Getenv("OTEL_TRACES_EXPORTER"), "none") {
			return run(cmd, args)
		}

		u, err := url.Parse(endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			fmt.Fprintln(cmd.ErrOrStderr(), "warning: invalid OTEL_EXPORTER_OTLP_TRACES_ENDPOINT; tracing disabled")
			return run(cmd, args)
		}
		// WithHTTPClient overrides the SDK's TLS settings. Never silently downgrade them.
		for _, prefix := range []string{"OTEL_EXPORTER_OTLP_", "OTEL_EXPORTER_OTLP_TRACES_"} {
			if os.Getenv(prefix+"CERTIFICATE") != "" || os.Getenv(prefix+"CLIENT_CERTIFICATE") != "" || os.Getenv(prefix+"CLIENT_KEY") != "" {
				fmt.Fprintln(cmd.ErrOrStderr(), "warning: custom OTLP certificates are unsupported; tracing disabled")
				return run(cmd, args)
			}
		}

		exporter, err := otlptracehttp.New(cmd.Context(),
			otlptracehttp.WithEndpointURL(endpoint),
			otlptracehttp.WithEncoding(otlptracehttp.EncodingProtobuf),
			otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}),
			otlptracehttp.WithHTTPClient(&http.Client{
				Timeout:       time.Second,
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			}),
		)
		if err != nil {
			fmt.Fprintln(cmd.ErrOrStderr(), "warning: OpenTelemetry exporter unavailable; tracing disabled")
			return run(cmd, args)
		}
		provider := sdktrace.NewTracerProvider(
			sdktrace.WithSyncer(exporter),
			sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", "tessariq"))),
		)
		ctx, span := provider.Tracer("tessariq").Start(cmd.Context(), "tessariq."+cmd.Name())
		cmd.SetContext(ctx)

		runErr := run(cmd, args)
		state := runner.StateSuccess
		if runErr != nil {
			state = runner.StateFailed
			var terminal *runner.TerminalStateError
			if errors.As(runErr, &terminal) {
				state = terminal.State
			}
			span.SetStatus(codes.Error, "")
		}
		span.SetAttributes(attribute.String("tessariq.state", string(state)))
		span.End()
		_ = provider.Shutdown(context.Background())
		return runErr
	}
	return cmd
}

func recordRunID(ctx context.Context, id string) {
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("tessariq.run.id", id))
}
