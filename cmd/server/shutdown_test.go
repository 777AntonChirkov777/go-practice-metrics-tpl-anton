package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"practice/internal/model"
	pb "practice/internal/proto"
	"practice/internal/shutdown"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func freePort(t *testing.T) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()

	_, port, err := net.SplitHostPort(l.Addr().String())
	require.NoError(t, err)

	return port
}

func waitReady(ctx context.Context, t *testing.T, baseURL string) {
	t.Helper()

	for {
		resp, err := http.Get(baseURL + "/")
		if err == nil {
			resp.Body.Close()
			return
		}

		select {
		case <-ctx.Done():
			t.Fatalf("сервер не начал принимать запросы: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func TestSignalSavesAcceptedMetrics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("на Windows тест не может послать процессу SIGTERM, SIGINT и SIGQUIT")
	}

	bin := buildBinary(t)

	for _, sig := range shutdown.Signals() {
		t.Run(sig.String(), func(t *testing.T) {
			port := freePort(t)
			file := filepath.Join(t.TempDir(), "metrics.json")
			baseURL := "http://127.0.0.1:" + port

			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()

			var stdout, stderr bytes.Buffer
			cmd := exec.CommandContext(ctx, bin)
			cmd.Env = append(os.Environ(),
				"ADDRESS=127.0.0.1:"+port,
				"STORE_INTERVAL=3600",
				"FILE_STORAGE_PATH="+file,
				"RESTORE=false",
				"DATABASE_DSN=",
				"KEY=",
				"CRYPTO_KEY=",
				"AUDIT_FILE=",
				"AUDIT_URL=",
				"CONFIG=",
			)
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			require.NoError(t, cmd.Start())

			waitReady(ctx, t, baseURL)

			resp, err := http.Post(baseURL+"/update/gauge/ShutdownProbe/1.5", "text/plain", nil)
			require.NoError(t, err)
			resp.Body.Close()
			require.Equal(t, http.StatusOK, resp.StatusCode)

			require.NoError(t, cmd.Process.Signal(sig))
			require.NoError(t, cmd.Wait(), "stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())

			assert.Equal(t, 0, cmd.ProcessState.ExitCode())
			assert.NotContains(t, stderr.String(), "goroutine ", "по сигналу не должно быть дампа горутин")

			data, err := os.ReadFile(file)
			require.NoError(t, err, "финальный дамп не записан\nstdout:\n%s", stdout.String())

			var saved []model.Metrics
			require.NoError(t, json.Unmarshal(data, &saved))

			var probe *model.Metrics
			for i := range saved {
				if saved[i].ID == "ShutdownProbe" {
					probe = &saved[i]
				}
			}
			require.NotNil(t, probe, "принятое обновление не попало в файл: %s", data)
			require.NotNil(t, probe.Value)
			assert.Equal(t, 1.5, *probe.Value)
		})
	}
}

func TestSignalSavesGRPCMetrics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("на Windows тест не может послать процессу SIGTERM, SIGINT и SIGQUIT")
	}

	bin := buildBinary(t)

	for _, sig := range shutdown.Signals() {
		t.Run(sig.String(), func(t *testing.T) {
			port := freePort(t)
			grpcAddr := "127.0.0.1:" + freePort(t)
			file := filepath.Join(t.TempDir(), "metrics.json")
			baseURL := "http://127.0.0.1:" + port

			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()

			var stdout, stderr bytes.Buffer
			cmd := exec.CommandContext(ctx, bin)
			cmd.Env = append(os.Environ(),
				"ADDRESS=127.0.0.1:"+port,
				"GRPC_ADDRESS="+grpcAddr,
				"STORE_INTERVAL=3600",
				"FILE_STORAGE_PATH="+file,
				"RESTORE=false",
				"DATABASE_DSN=",
				"KEY=",
				"CRYPTO_KEY=",
				"AUDIT_FILE=",
				"AUDIT_URL=",
				"TRUSTED_SUBNET=",
				"CONFIG=",
			)
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			require.NoError(t, cmd.Start())

			waitReady(ctx, t, baseURL)

			conn, err := grpc.NewClient(grpcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
			require.NoError(t, err)
			defer conn.Close()

			_, err = pb.NewMetricsClient(conn).UpdateMetrics(ctx, &pb.UpdateMetricsRequest{Metrics: []*pb.Metric{
				{Id: "GRPCProbe", Type: pb.Metric_COUNTER, Delta: 7},
			}})
			require.NoError(t, err)

			resp, err := http.Get(baseURL + "/value/counter/GRPCProbe")
			require.NoError(t, err)
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			assert.Equal(t, "7", string(body))

			require.NoError(t, cmd.Process.Signal(sig))
			require.NoError(t, cmd.Wait(), "stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())

			assert.Equal(t, 0, cmd.ProcessState.ExitCode())

			data, err := os.ReadFile(file)
			require.NoError(t, err, "финальный дамп не записан\nstdout:\n%s", stdout.String())

			var saved []model.Metrics
			require.NoError(t, json.Unmarshal(data, &saved))

			var probe *model.Metrics
			for i := range saved {
				if saved[i].ID == "GRPCProbe" {
					probe = &saved[i]
				}
			}
			require.NotNil(t, probe, "метрика из gRPC не попала в файл: %s", data)
			require.NotNil(t, probe.Delta)
			assert.Equal(t, int64(7), *probe.Delta)
		})
	}
}
