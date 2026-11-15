package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPortOf cobre os formatos de AKANBAN_ADDR.
func TestPortOf(t *testing.T) {
	for in, want := range map[string]string{"": "8080", ":8080": "8080", "0.0.0.0:9000": "9000", "semporta": "8080", "x:": "8080"} {
		if got := portOf(in); got != want {
			t.Fatalf("portOf(%q)=%q want %q", in, got, want)
		}
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestRun prova saudavel (200 em /healthz), 503 e erro de conexao (vermelho visto: 503 e erro dao 1).
func TestRun(t *testing.T) {
	st := 200
	rt := rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/healthz" || r.URL.Host != "127.0.0.1:9000" {
			t.Fatalf("alvo inesperado: %s", r.URL)
		}
		rec := httptest.NewRecorder()
		rec.WriteHeader(st)
		return rec.Result(), nil
	})
	if run("0.0.0.0:9000", rt) != 0 {
		t.Fatal("200 deveria ser saudavel")
	}
	st = 503
	if run("0.0.0.0:9000", rt) != 1 {
		t.Fatal("503 deveria ser nao saudavel")
	}
	err := rtFunc(func(*http.Request) (*http.Response, error) { return nil, http.ErrHandlerTimeout })
	if run(":9000", err) != 1 || !strings.Contains(http.ErrHandlerTimeout.Error(), "timeout") {
		t.Fatal("erro de conexao deveria ser nao saudavel")
	}
}
