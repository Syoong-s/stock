// Command preview is an isolated, loopback-only test fixture. It is not
// linked into the Windows release. No network API keys should be provided.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Syoong-s/stock/app/internal/desk"
	"github.com/Syoong-s/stock/app/internal/example"
	"github.com/Syoong-s/stock/app/internal/research"
)

type fakeProvider struct{}

// Seal accepts only a public test token. This preview never stores real keys.
func (fakeProvider) Seal(secret, _ string) (string, error) {
	if secret != "demo-key" {
		return "", errors.New("开发预览仅接受 demo-key，请勿填写真实密钥")
	}
	return "demo", nil
}

// Open returns a dummy credential for the offline provider.
func (fakeProvider) Open(_, _ string) (string, error) { return "demo", nil }

// Run simulates the async request; it cannot connect to a remote endpoint.
func (fakeProvider) Run(ctx context.Context, r research.Request, _ string) (research.Findings, []research.Source, error) {
	select {
	case <-ctx.Done():
		return research.Findings{}, nil, ctx.Err()
	case <-time.After(800 * time.Millisecond):
	}
	report := example.Report(r.Symbol, r.Config, r.Reference)
	return report.Findings, report.Sources, nil
}

// main exposes only POST JSON to the development Vite proxy.
func main() {
	dir, err := os.MkdirTemp("", "guanwei-preview-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	s := desk.Open(dir, example.Feed{}, fakeProvider{}, fakeProvider{}, example.Clock)
	defer s.Close()
	b := desk.NewBridge(s, func(string) error { return nil })
	mux := http.NewServeMux()
	mux.HandleFunc("POST /__preview", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "http://127.0.0.1:5173" || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "forbidden", 403)
			return
		}
		var command struct {
			Action string     `json:"action"`
			Input  desk.Input `json:"input"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&command) != nil {
			http.Error(w, "invalid JSON", 400)
			return
		}
		data, err := b.Call(command.Action, command.Input)
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(err.Error())
			return
		}
		json.NewEncoder(w).Encode(data)
	})
	srv := http.Server{Addr: "127.0.0.1:38192", Handler: mux, ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 30 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		log.Println(err)
		return
	}
	go func() { <-ctx.Done(); srv.Close() }()
	fmt.Println("Guanwei preview ready")
	if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
		log.Println(err)
	}
}
