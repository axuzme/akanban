// Package webhookrx é o receptor HTTP local da suíte: registra cada entrega
// de webhook (cabeçalhos, corpo bruto, veredito de assinatura, duplicata) e
// pode falhar sob comando para induzir reentrega (at-least-once, §6.7).
package webhookrx

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/axuzme/akanban/conformance/sigverify"
)

// Delivery é uma entrega recebida.
type Delivery struct {
	Endpoint   string
	At         time.Time
	Header     http.Header
	Body       []byte
	Event      map[string]any // CloudEvent parseado (nil se corpo inválido)
	Sig        sigverify.Result
	Duplicate  bool // Akanban-Event-Id já visto neste endpoint
	RespStatus int  // status que o receptor devolveu
}

// EventID devolve o Akanban-Event-Id.
func (d Delivery) EventID() string { return d.Header.Get("Akanban-Event-Id") }

// Receiver é o servidor de recepção.
type Receiver struct {
	srv       *http.Server
	ln        net.Listener
	publicURL string

	mu      sync.Mutex
	list    []Delivery
	secrets map[string][]string
	seen    map[string]map[string]bool
	modes   map[string]int // endpoint -> status a responder (0 = 200)
	failN   map[string]int // endpoint -> próximas N entregas respondem failStatus
	failSt  map[string]int
}

// New inicia o receptor em listen ("127.0.0.1:0" aceito). publicURL é a base
// que o servidor sob teste alcança; vazio = http://<addr real>.
// O quê: sobe o listener. Onde: setup da suíte (runner).
func New(listen, publicURL string) (*Receiver, error) {
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, err
	}
	r := &Receiver{ln: ln, secrets: map[string][]string{}, seen: map[string]map[string]bool{},
		modes: map[string]int{}, failN: map[string]int{}, failSt: map[string]int{}}
	r.publicURL = strings.TrimRight(publicURL, "/")
	if r.publicURL == "" {
		r.publicURL = "http://" + ln.Addr().String()
	}
	r.srv = &http.Server{Handler: http.HandlerFunc(r.handle), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = r.srv.Serve(ln) }() // Serve retorna ErrServerClosed no Close; sem outro erro a reportar
	return r, nil
}

// Close encerra o servidor.
func (r *Receiver) Close() { _ = r.srv.Close() }

// Endpoint devolve a URL pública do endpoint nomeado.
// O quê: URL única por assinatura. Onde: criação de subscriptions.
func (r *Receiver) Endpoint(name string) string { return r.publicURL + "/hook/" + name }

// SetSecrets define os segredos aceitos para verificar assinaturas do endpoint.
func (r *Receiver) SetSecrets(name string, secrets ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.secrets[name] = secrets
}

// SetStatus fixa o status de resposta do endpoint (0 = 200).
func (r *Receiver) SetStatus(name string, status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.modes[name] = status
}

// FailNext faz as próximas n entregas do endpoint responderem status (ex.: 500).
func (r *Receiver) FailNext(name string, n, status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failN[name], r.failSt[name] = n, status
}

// handle registra e responde a uma entrega.
// O quê: lê corpo bruto, verifica assinatura, marca duplicata, aplica modo.
func (r *Receiver) handle(w http.ResponseWriter, req *http.Request) {
	name := strings.TrimPrefix(req.URL.Path, "/hook/")
	body, _ := io.ReadAll(io.LimitReader(req.Body, 4<<20)) // corpo parcial só afeta a assinatura, que então falha e é registrada
	r.mu.Lock()
	d := Delivery{Endpoint: name, At: time.Now(), Header: req.Header.Clone(), Body: body}
	var ev map[string]any
	if json.Unmarshal(body, &ev) == nil {
		d.Event = ev
	}
	if req.Method != http.MethodPost {
		d.Sig = sigverify.Result{Reason: sigverify.ReasonMalformedHeader}
	} else {
		d.Sig = sigverify.VerifyAny(r.secrets[name], req.Header.Get("Akanban-Signature"), body, time.Now(), sigverify.DefaultTolerance)
	}
	if r.seen[name] == nil {
		r.seen[name] = map[string]bool{}
	}
	if id := d.EventID(); id != "" {
		d.Duplicate = r.seen[name][id]
	}
	status := r.modes[name]
	if r.failN[name] > 0 {
		r.failN[name]--
		status = r.failSt[name]
	} else if d.Sig.Valid && d.EventID() != "" {
		r.seen[name][d.EventID()] = true
	}
	if status == 0 {
		status = http.StatusOK
	}
	d.RespStatus = status
	r.list = append(r.list, d)
	r.mu.Unlock()
	w.WriteHeader(status)
}

// All devolve cópia das entregas do endpoint ("" = todas).
func (r *Receiver) All(name string) []Delivery {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Delivery
	for _, d := range r.list {
		if name == "" || d.Endpoint == name {
			out = append(out, d)
		}
	}
	return out
}

// Wait espera até timeout por uma entrega do endpoint que satisfaça pred.
// O quê: polling curto. Onde: checks de webhook.
func (r *Receiver) Wait(name string, timeout time.Duration, pred func(Delivery) bool) (Delivery, bool) {
	deadline := time.Now().Add(timeout)
	for {
		for _, d := range r.All(name) {
			if pred == nil || pred(d) {
				return d, true
			}
		}
		if time.Now().After(deadline) {
			return Delivery{}, false
		}
		time.Sleep(40 * time.Millisecond)
	}
}
