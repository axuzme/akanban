package app

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var blockedNets = func() []netip.Prefix {
	var out []netip.Prefix
	for _, c := range []string{"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.168.0.0/16", "198.18.0.0/15", "224.0.0.0/4", "240.0.0.0/4", "::/128", "::1/128", "fc00::/7", "fe80::/10", "ff00::/8"} {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}()

// isBlockedIP informa se o IP é privado/loopback/link-local/metadata/mapeado (spec/06 §6.12.1).
func isBlockedIP(ip net.IP) bool {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	a = a.Unmap()
	for _, p := range blockedNets {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// checkTarget valida o destino do webhook na criação: https, sem userinfo, porta 443, host público.
// Com AKANBAN_ALLOW_INSECURE_WEBHOOK_TARGETS=true (dev/test) aceita http e IPs privados.
func (s *Server) checkTarget(ctx context.Context, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Hostname() == "" {
		return errors.New("url inválida")
	}
	if s.cfg.AllowInsecureTargets {
		if u.Scheme != "https" && u.Scheme != "http" {
			return errors.New("esquema deve ser http(s)")
		}
		return nil
	}
	if u.Scheme != "https" {
		return errors.New("esquema deve ser https")
	}
	if p := u.Port(); p != "" && p != "443" {
		return errors.New("porta deve ser 443")
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" || strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".localhost") {
		return errors.New("destino não permitido")
	}
	_, err = s.resolvePublic(ctx, h)
	return err
}

// resolvePublic resolve o host e exige que TODOS os IPs sejam públicos; devolve o primeiro (pin).
func (s *Server) resolvePublic(ctx context.Context, host string) (net.IP, error) {
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		rc, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		addrs, err := net.DefaultResolver.LookupIPAddr(rc, host)
		if err != nil || len(addrs) == 0 {
			return nil, errors.New("host não resolve")
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	for _, ip := range ips {
		if isBlockedIP(ip) {
			return nil, errors.New("destino resolve para endereço não público")
		}
	}
	return ips[0], nil
}

// dialPinned conecta ao IP JÁ validado (anti DNS rebinding); em modo inseguro conecta direto.
func (s *Server) dialPinned(ctx context.Context, network, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 5 * time.Second}
	if s.cfg.AllowInsecureTargets {
		return d.DialContext(ctx, network, addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ip, err := s.resolvePublic(ctx, host)
	if err != nil {
		return nil, errBlocked
	}
	return d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
}

var errBlocked = errors.New("blocked_target")
