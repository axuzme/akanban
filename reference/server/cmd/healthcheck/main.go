// Comando healthcheck: probe HTTP local para o HEALTHCHECK do Docker.
//
// O quê: faz GET em http://127.0.0.1:<porta>/healthz (porta de AKANBAN_ADDR, default 8080) com timeout
// curto e sai 0 se 200, 1 caso contrário. Só stdlib, para compilar estático (CGO_ENABLED=0).
// Onde: HEALTHCHECK do Dockerfile do servidor de referência; a imagem é distroless (sem shell/curl).
package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// main devolve o exit code de run (contrato com o runtime de container: 0 saudável, 1 não).
func main() { os.Exit(run(os.Getenv("AKANBAN_ADDR"), http.DefaultTransport)) }

// portOf extrai a porta de um AKANBAN_ADDR (":8080", "0.0.0.0:9000"); vazio ou sem porta cai em 8080.
func portOf(addr string) string {
	if i := strings.LastIndex(addr, ":"); i >= 0 && i < len(addr)-1 {
		return addr[i+1:]
	}
	return "8080"
}

// run faz o probe único em /healthz; escreve o motivo em stderr quando não saudável.
func run(addr string, rt http.RoundTripper) int {
	c := &http.Client{Timeout: 3 * time.Second, Transport: rt}
	resp, err := c.Get("http://127.0.0.1:" + portOf(addr) + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "healthcheck: status", resp.StatusCode)
		return 1
	}
	return 0
}
