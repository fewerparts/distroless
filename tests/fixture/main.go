package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/fewerparts/distroless/internal/probe"
)

func main() {
	cwd, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	r := probe.Result{Arch: runtime.GOARCH, UID: os.Getuid(), GID: os.Getgid(), Home: os.Getenv("HOME"), WorkingDir: cwd, Checks: map[string]string{}}
	record := func(name string, err error) {
		r.Checks[name] = "pass"
		if err != nil {
			r.Checks[name] = err.Error()
		}
	}
	record("account", account())
	record("capabilities", capabilities())
	record("read_only_root", readOnlyRoot())
	record("tmpfs", writeTemp())
	record("dns", dns())
	record("timezones", zones())
	roots, err := x509.SystemCertPool()
	if err == nil {
		r.TrustedRoots = len(roots.Subjects())
		if r.TrustedRoots == 0 {
			err = errors.New("system CA store is empty")
		}
	}
	record("ca_bundle", err)
	if err == nil {
		checkTLS(roots, record)
	}
	if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
		log.Fatal(err)
	}
}

func account() error {
	u, err := user.Current()
	if err != nil {
		return err
	}
	g, err := user.LookupGroupId("65532")
	if err != nil {
		return err
	}
	if u.Uid != "65532" || u.Gid != "65532" || u.Username != "nonroot" || g.Name != "nonroot" || u.HomeDir != "/home/nonroot" {
		return fmt.Errorf("expected nonroot:nonroot and /home/nonroot, got %+v %+v", u, g)
	}
	return nil
}

func capabilities() error {
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return err
	}
	for _, field := range []string{"CapInh", "CapPrm", "CapEff", "CapBnd", "CapAmb"} {
		if !strings.Contains(string(raw), field+":\t0000000000000000\n") {
			return fmt.Errorf("expected %s to be zero", field)
		}
	}
	if !strings.Contains(string(raw), "NoNewPrivs:\t1\n") {
		return errors.New("expected no-new-privileges")
	}
	return nil
}

func readOnlyRoot() error {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 5 && fields[4] == "/" && slices.Contains(strings.Split(fields[5], ","), "ro") {
			file, err := os.CreateTemp("/", "unexpected-*")
			if err == nil {
				file.Close()
				os.Remove(file.Name())
				return errors.New("unexpected write to /")
			}
			if !errors.Is(err, syscall.EROFS) && !errors.Is(err, os.ErrPermission) {
				return err
			}
			return nil
		}
	}
	return errors.New("expected read-only /")
}

func writeTemp() error {
	f, err := os.CreateTemp("/tmp", "fixture-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString("ok"); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	data, err := os.ReadFile(f.Name())
	if err != nil {
		return err
	}
	if string(data) != "ok" {
		return errors.New("could not read back /tmp file")
	}
	return nil
}

func dns() error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	hosts, err := net.DefaultResolver.LookupIP(ctx, "ip4", "localhost")
	if err != nil || len(hosts) == 0 || !hosts[0].IsLoopback() {
		return fmt.Errorf("expected localhost loopback, got %v (%v)", hosts, err)
	}
	server, err := net.ListenPacket("udp4", "127.0.0.1:53")
	if err != nil {
		return err
	}
	defer server.Close()
	done := make(chan error, 1)
	go func() { done <- serveDNS(server) }()
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", "fixture.test.")
	if err != nil {
		return err
	}
	if len(ips) != 1 || ips[0].String() != "192.0.2.42" {
		return fmt.Errorf("expected 192.0.2.42, got %v", ips)
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func serveDNS(server net.PacketConn) error {
	buf := make([]byte, 4096)
	n, addr, err := server.ReadFrom(buf)
	if err != nil {
		return err
	}
	var query dnsmessage.Message
	if err := query.Unpack(buf[:n]); err != nil {
		return err
	}
	if len(query.Questions) != 1 || query.Questions[0].Name.String() != "fixture.test." || query.Questions[0].Type != dnsmessage.TypeA {
		return fmt.Errorf("unexpected DNS question %v", query.Questions)
	}
	answer := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: query.ID, Response: true, Authoritative: true, RecursionAvailable: true},
		Questions: query.Questions,
		Answers: []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: query.Questions[0].Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET},
			Body:   &dnsmessage.AResource{A: [4]byte{192, 0, 2, 42}},
		}},
	}
	raw, err := answer.Pack()
	if err != nil {
		return err
	}
	_, err = server.WriteTo(raw, addr)
	return err
}

func zones() error {
	for _, name := range []string{"America/New_York", "US/Eastern"} {
		zone, err := time.LoadLocation(name)
		if err != nil {
			return err
		}
		for month, hours := range map[time.Month]int{time.January: -5, time.July: -4} {
			_, offset := time.Date(2026, month, 1, 12, 0, 0, 0, zone).Zone()
			if offset != hours*3600 {
				return fmt.Errorf("%s %s: expected %d seconds, got %d", name, month, hours*3600, offset)
			}
		}
	}
	if _, offset := time.Now().Local().Zone(); offset != 0 {
		return fmt.Errorf("expected UTC default, got offset %d", offset)
	}
	return nil
}

func checkTLS(roots *x509.CertPool, record func(string, error)) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	request := func(pool *x509.CertPool) error {
		client := http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}, Timeout: 3 * time.Second}
		defer client.CloseIdleConnections()
		resp, err := client.Get(server.URL)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 204 {
			return fmt.Errorf("expected HTTP 204, got %s", resp.Status)
		}
		return nil
	}
	err := request(roots)
	var unknown x509.UnknownAuthorityError
	if errors.As(err, &unknown) {
		record("tls_untrusted", nil)
	} else {
		record("tls_untrusted", fmt.Errorf("expected unknown authority, got %v", err))
	}
	trusted := roots.Clone()
	trusted.AddCert(server.Certificate())
	record("tls_trusted", request(trusted))
}
