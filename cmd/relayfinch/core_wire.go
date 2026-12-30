package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"os"
	"strconv"
	"time"
)

type coreEndpoint struct {
	Protocol, PID, Port int
	Birth, Token        string
	Certificate         []byte
	Build               buildIdentity
}
type coreRequest struct {
	Protocol                                           int
	Token, Action, Workspace, Thread, Scope, Body, Key string
}
type cliOperation struct {
	Args  []string
	Stdin string
}
type coreReply struct {
	Error string
	Data  json.RawMessage
}

func listenCore() (net.Listener, coreEndpoint) {
	// Only the public certificate and the per-process client capability
	// leave memory, in an owner-only directory outside every workspace.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	check(err)
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der := must(x509.CreateCertificate(rand.Reader, cert, cert, pub, priv))
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}}}
	l := must(tls.Listen("tcp4", "127.0.0.1:0", cfg))
	pid := os.Getpid()
	return l, coreEndpoint{Protocol: coreProtocol, PID: pid, Birth: birth(pid), Port: l.Addr().(*net.TCPAddr).Port, Certificate: der, Token: rand.Text(), Build: runningBuild()}
}
func readEndpoint() (ep coreEndpoint, live bool) {
	if !readCore(corePath("endpoint.json"), &ep) {
		return ep, false
	}
	require(ep.PID > 0 && ep.Birth != "" && ep.Birth != "unknown" && ep.Token != "", "invalid_core_endpoint")
	return ep, !dead(ep.PID, ep.Birth)
}
func (ep coreEndpoint) call(ctx context.Context, req coreRequest) (reply coreReply, err error) {
	if ep.Protocol != coreProtocol {
		return reply, errors.New("incompatible_core")
	}
	cert, e := x509.ParseCertificate(ep.Certificate)
	if e != nil {
		return reply, errors.New("invalid_core_certificate")
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	d := tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: "127.0.0.1"}}
	conn, e := d.DialContext(ctx, "tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(ep.Port)))
	if e != nil {
		return reply, errors.New("core_unavailable")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	req.Protocol = coreProtocol
	req.Token = ep.Token
	if json.NewEncoder(conn).Encode(req) != nil || json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&reply) != nil {
		return reply, errors.New("operation_unconfirmed_check_status")
	}
	if reply.Error != "" {
		return reply, errors.New(reply.Error)
	}
	return reply, nil
}
func (ep coreEndpoint) receive(c net.Conn, handle func(coreRequest) coreReply) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	var req coreRequest
	if json.NewDecoder(io.LimitReader(c, 8<<20)).Decode(&req) != nil || req.Protocol != coreProtocol || subtle.ConstantTimeCompare([]byte(req.Token), []byte(ep.Token)) != 1 {
		return
	}
	c.SetDeadline(time.Now().Add(40 * time.Second))
	json.NewEncoder(c).Encode(handle(req))
}
