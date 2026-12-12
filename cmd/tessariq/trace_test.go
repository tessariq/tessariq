package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"github.com/tessariq/tessariq/internal/runner"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

type traceTransport func(*http.Request) (*http.Response, error)

func (f traceTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCommandTrace(t *testing.T) {
	const endpoint = "https://collector.invalid/v1/traces"
	const runID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_TRACES_EXPORTER", "otlp")
	t.Setenv("OTEL_SDK_DISABLED", "false")
	t.Setenv("OTEL_TRACES_SAMPLER", "always_on")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_COMPRESSION", "none")
	for _, name := range []string{"RESOURCE_ATTRIBUTES", "ATTRIBUTE_COUNT_LIMIT", "ATTRIBUTE_VALUE_LENGTH_LIMIT", "SPAN_ATTRIBUTE_COUNT_LIMIT", "SPAN_ATTRIBUTE_VALUE_LENGTH_LIMIT"} {
		t.Setenv("OTEL_"+name, "")
	}
	for _, prefix := range []string{"OTEL_EXPORTER_OTLP_", "OTEL_EXPORTER_OTLP_TRACES_"} {
		for _, name := range []string{"HEADERS", "CERTIFICATE", "CLIENT_CERTIFICATE", "CLIENT_KEY"} {
			t.Setenv(prefix+name, "")
		}
	}

	var body []byte
	var requests int
	redirect := false
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = traceTransport(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		requests++
		if redirect {
			return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"https://other.invalid"}}, Body: http.NoBody}, nil
		}
		require.Equal(t, endpoint, req.URL.String())
		var err error
		body, err = io.ReadAll(req.Body)
		require.NoError(t, err)
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})

	failure := &runner.TerminalStateError{State: runner.StateTimeout, Cause: errors.New("sensitive failure")}
	cmd := tracedCommand(&cobra.Command{
		Use: "run <task>",
		RunE: func(cmd *cobra.Command, _ []string) error {
			recordRunID(cmd.Context(), runID)
			return failure
		},
	})
	cmd.SetContext(context.Background())
	cmd.SetErr(io.Discard)
	args := []string{"sensitive-task.md"}
	require.ErrorIs(t, cmd.RunE(cmd, args), failure)
	require.Nil(t, body)

	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", endpoint)
	for name, value := range map[string]string{
		"OTEL_TRACES_EXPORTER":                 "NoNe",
		"OTEL_SDK_DISABLED":                    "TRUE",
		"OTEL_EXPORTER_OTLP_CERTIFICATE":       "sensitive-ca",
		"OTEL_EXPORTER_OTLP_TRACES_CLIENT_KEY": "sensitive-key",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, value)
			var stderr bytes.Buffer
			cmd.SetErr(&stderr)
			before := requests
			require.ErrorIs(t, cmd.RunE(cmd, args), failure)
			require.Equal(t, before, requests)
			require.NotContains(t, stderr.String(), "sensitive")
		})
	}
	require.ErrorIs(t, cmd.RunE(cmd, args), failure)
	var batch collector.ExportTraceServiceRequest
	require.NoError(t, proto.Unmarshal(body, &batch))
	require.Len(t, batch.ResourceSpans, 1)
	span := batch.ResourceSpans[0].ScopeSpans[0].Spans[0]
	require.Equal(t, "tessariq.run", span.Name)
	require.Equal(t, tracepb.Status_STATUS_CODE_ERROR, span.Status.Code)
	attrs := map[string]string{}
	for _, kv := range span.Attributes {
		attrs[kv.Key] = kv.Value.GetStringValue()
	}
	require.Equal(t, map[string]string{
		"tessariq.state":  "timeout",
		"tessariq.run.id": runID,
	}, attrs)
	require.NotContains(t, string(body), "sensitive")

	redirect = true
	requests = 0
	require.ErrorIs(t, cmd.RunE(cmd, args), failure)
	require.Equal(t, 1, requests)
}
