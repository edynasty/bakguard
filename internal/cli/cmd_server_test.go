package cli_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/cli"
	"github.com/edynasty/bakguard/internal/crypto"
	"github.com/edynasty/bakguard/internal/server"
)

func TestCLIServerTokenCreate(t *testing.T) {
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	t.Setenv("BAKGUARD_ACTOR", "")

	code, out, errOut := runCLI(t, "", "server", "token", "create", "--name", "laptop-mac", "--scopes", "read,write", "--host-prefix", "mac-", "--json")
	if code != 0 {
		t.Fatalf("server token create exit=%d out=%s err=%s", code, out, errOut)
	}

	var res struct {
		Name        string   `json:"name"`
		Token       string   `json:"token"`
		TokenHash   string   `json:"token_hash"`
		Scopes      []string `json:"scopes"`
		HostPrefix  string   `json:"host_prefix"`
		ShowOnce    bool     `json:"show_once"`
		YAMLSnippet string   `json:"yaml_snippet"`
	}
	mustUnmarshalJSON(t, out, &res)

	if res.Name != "laptop-mac" || !strings.HasPrefix(res.Token, "bkg_") {
		t.Fatalf("unexpected token create response: %+v", res)
	}
	if res.TokenHash != server.HashToken(res.Token) || len(res.TokenHash) != 64 {
		t.Fatalf("token_hash mismatch: got %q, want %q", res.TokenHash, server.HashToken(res.Token))
	}
	if len(res.Scopes) != 2 || res.Scopes[0] != "read" || res.Scopes[1] != "write" {
		t.Fatalf("scopes = %v, want [read write]", res.Scopes)
	}
	if res.HostPrefix != "mac-" || !res.ShowOnce {
		t.Fatalf("unexpected host_prefix/show_once: %+v", res)
	}
	if !strings.Contains(res.YAMLSnippet, res.TokenHash) || strings.Contains(res.YAMLSnippet, res.Token) {
		t.Fatalf("yaml_snippet must contain token_hash and never raw token:\n%s", res.YAMLSnippet)
	}

	// Human output emits token once + snippet.
	code, out, errOut = runCLI(t, "", "server", "token", "create", "--name", "ci-read", "--scopes", "read")
	if code != 0 {
		t.Fatalf("human server token create exit=%d out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(out, "bkg_") || !strings.Contains(out, "token_hash:") {
		t.Fatalf("human output missing token or yaml snippet:\n%s", out)
	}

	// Invalid scope rejected.
	if code, _, _ := runCLI(t, "", "server", "token", "create", "--name", "bad", "--scopes", "superuser", "--json"); code == 0 {
		t.Fatal("expected invalid scope to fail")
	}

	// Rejected in agent mode.
	t.Setenv("BAKGUARD_AGENT_MODE", "1")
	if code, _, _ := runCLI(t, "", "server", "token", "create", "--name", "agent-tok", "--scopes", "read", "--json"); code == 0 {
		t.Fatal("expected server token create to be rejected in BAKGUARD_AGENT_MODE=1")
	}
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	if code, _, _ := runCLI(t, "", "--actor", "agent:antigravity", "server", "token", "create", "--name", "agent-tok", "--scopes", "read", "--json"); code == 0 {
		t.Fatal("expected server token create to be rejected for agent actor")
	}
}

func TestCLIServerExportRecoveryKit(t *testing.T) {
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	t.Setenv("BAKGUARD_ACTOR", "")

	tmpDir := t.TempDir()
	atRestDEK, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	cloudDEK, cloudKeyID, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	atRestKey := filepath.Join(tmpDir, "at-rest.key")
	cloudKey := filepath.Join(tmpDir, "cloud.key")
	if err := crypto.SaveKeyFile(atRestKey, atRestDEK); err != nil {
		t.Fatal(err)
	}
	if err := crypto.SaveKeyFile(cloudKey, cloudDEK); err != nil {
		t.Fatal(err)
	}

	_, tokHash, _ := server.GenerateToken()
	srvCfgPath := filepath.Join(tmpDir, "server.yaml")
	srvYAML := "data_dir: " + filepath.Join(tmpDir, "srv-data") + "\n" +
		"at_rest_keyfile: " + atRestKey + "\n" +
		"tokens:\n" +
		"  - name: client\n" +
		"    token_hash: " + tokHash + "\n" +
		"    scopes: [read, write]\n" +
		"offload:\n" +
		"  - name: s3-dr\n" +
		"    interval: 15m\n" +
		"    remote:\n" +
		"      name: s3-dr\n" +
		"      type: s3\n" +
		"      endpoint: https://user:secret-url-pass@s3.example.com\n" +
		"      bucket: dr-bucket\n" +
		"      client_secret: secret-oauth-client\n" +
		"      encrypt: true\n" +
		"      key_file: " + cloudKey + "\n"
	if err := os.WriteFile(srvCfgPath, []byte(srvYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	kitPath := filepath.Join(tmpDir, "out", "recovery-kit.json")

	// Rejected in agent mode.
	t.Setenv("BAKGUARD_AGENT_MODE", "1")
	if code, _, _ := runCLI(t, "", "server", "export-recovery-kit", "--config", srvCfgPath, "--out", kitPath, "--json"); code == 0 {
		t.Fatal("expected export-recovery-kit to fail in agent mode")
	}
	t.Setenv("BAKGUARD_AGENT_MODE", "")

	code, out, errOut := runCLI(t, "", "server", "export-recovery-kit", "--config", srvCfgPath, "--out", kitPath, "--json")
	if code != 0 {
		t.Fatalf("export-recovery-kit exit=%d out=%s err=%s", code, out, errOut)
	}

	info, err := os.Stat(kitPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("recovery kit perm = %o, want 0600", info.Mode().Perm())
	}

	rawKit, err := os.ReadFile(kitPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{tokHash, "secret-url-pass", "secret-oauth-client"} {
		if strings.Contains(string(rawKit), forbidden) {
			t.Fatalf("recovery kit leaked secret %q", forbidden)
		}
	}
	var kit server.RecoveryKit
	mustUnmarshalJSON(t, string(rawKit), &kit)
	if len(kit.OffloadTargets) != 1 || kit.OffloadTargets[0].Key == nil || kit.OffloadTargets[0].Key.KeyID != cloudKeyID {
		t.Fatalf("unexpected recovery kit: %+v", kit)
	}
	// Stdout must not print raw DEK material.
	if strings.Contains(out, kit.OffloadTargets[0].Key.DEKB64) {
		t.Fatal("export-recovery-kit stdout must not leak raw DEK base64")
	}
}

func TestCLIServerStartAndStoreFactory(t *testing.T) {
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	t.Setenv("BAKGUARD_ACTOR", "")

	tmpDir := t.TempDir()
	home := filepath.Join(tmpDir, "home")
	cliCfg := filepath.Join(tmpDir, "cli", "config.yaml")
	cliData := filepath.Join(tmpDir, "cli", "data")
	workDir := filepath.Join(tmpDir, "work")
	srvData := filepath.Join(tmpDir, "srv-data")
	for _, d := range []string{home, workDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("HOME", home)
	t.Setenv("BAKGUARD_CONFIG", cliCfg)
	t.Setenv("BAKGUARD_DATA_DIR", cliData)

	rawTok, tokHash, err := server.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	srvCfgPath := filepath.Join(tmpDir, "server.yaml")
	srvYAML := "listen_addr: 127.0.0.1:0\n" +
		"data_dir: " + srvData + "\n" +
		"tokens:\n" +
		"  - name: cli-rw\n" +
		"    token_hash: " + tokHash + "\n" +
		"    scopes: [read, write]\n"
	if err := os.WriteFile(srvCfgPath, []byte(srvYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	pr, pw := io.Pipe()
	var errBuf bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmdErrCh := make(chan error, 1)
	go func() {
		root := cli.NewRootCmd()
		root.SetArgs([]string{"server", "start", "--config", srvCfgPath, "--no-offload", "--json"})
		root.SetOut(pw)
		root.SetErr(&errBuf)
		err := root.ExecuteContext(ctx)
		_ = pw.Close()
		cmdErrCh <- err
	}()

	scanner := bufio.NewScanner(pr)
	if !scanner.Scan() {
		t.Fatalf("failed to read startup JSON line (err=%v, scanErr=%v, stderr=%s)", <-cmdErrCh, scanner.Err(), errBuf.String())
	}
	var startInfo struct {
		ListenAddr string `json:"listen_addr"`
		Mode       string `json:"mode"`
		Indexed    bool   `json:"indexed"`
	}
	mustUnmarshalJSON(t, scanner.Text(), &startInfo)
	if startInfo.ListenAddr == "" || !startInfo.Indexed {
		t.Fatalf("unexpected start info: %+v", startInfo)
	}
	baseURL := "http://" + startInfo.ListenAddr

	// Health & embedded Web UI return 200.
	resp, err := http.Get(baseURL + "/api/v1/health")
	if err != nil {
		t.Fatalf("GET health: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d, want 200", resp.StatusCode)
	}

	respUI, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	_ = respUI.Body.Close()
	if respUI.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", respUI.StatusCode)
	}

	// CLI storefactory: register server remote, test, save sensitive file, and sync push!
	if !cli.HasStoreBuilder("server") {
		t.Fatal("expected 'server' store builder to be registered in storefactory")
	}
	t.Setenv("TEST_BAKGUARD_SRV_TOKEN", rawTok)

	if code, out, errOut := runCLI(t, "", "init", "--json"); code != 0 {
		t.Fatalf("cli init exit=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := runCLI(t, "", "remote", "add", "aio", "--type", "server", "--server-url", baseURL, "--token-env", "TEST_BAKGUARD_SRV_TOKEN", "--trust-private", "--json"); code != 0 {
		t.Fatalf("remote add server exit=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := runCLI(t, "", "remote", "test", "aio", "--json"); code != 0 || !strings.Contains(out, `"ok": true`) {
		t.Fatalf("remote test aio exit=%d out=%s err=%s", code, out, errOut)
	}

	envFile := filepath.Join(workDir, ".env")
	if err := os.WriteFile(envFile, []byte("TOKEN=server-cli-e2e\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runCLI(t, "", "save", envFile, "--reason", "cli server push", "--json"); code != 0 {
		t.Fatalf("save exit=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := runCLI(t, "", "sync", "push", "--remote", "aio", "--json"); code != 0 {
		t.Fatalf("sync push to server exit=%d out=%s err=%s", code, out, errOut)
	}

	// Wrong token error must redact token completely.
	const badSecret = "bkg_wrong_secret_never_leak_cli"
	t.Setenv("BAKGUARD_SERVER_TOKEN", badSecret)
	if code, out, errOut := runCLI(t, "", "remote", "add", "aio-bad", "--type", "server", "--server-url", baseURL, "--json"); code != 0 {
		t.Fatalf("remote add aio-bad exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut := runCLI(t, "", "remote", "test", "aio-bad", "--json")
	if code == 0 {
		t.Fatal("expected remote test aio-bad to fail")
	}
	if strings.Contains(out+errOut, badSecret) {
		t.Fatalf("CLI error leaked BAKGUARD_SERVER_TOKEN: out=%s err=%s", out, errOut)
	}

	// Graceful shutdown on context cancellation.
	cancel()
	select {
	case err := <-cmdErrCh:
		if err != nil {
			t.Fatalf("server start shutdown returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server start did not shut down cleanly within timeout")
	}
}

func TestCLIServerStartTLS(t *testing.T) {
	tmpDir := t.TempDir()
	certFile, keyFile := writeSelfSignedCert(t, tmpDir)
	_, tokHash, _ := server.GenerateToken()

	srvCfgPath := filepath.Join(tmpDir, "server-tls.yaml")
	srvYAML := "listen_addr: 127.0.0.1:0\n" +
		"data_dir: " + filepath.Join(tmpDir, "srv-data") + "\n" +
		"tls_cert_file: " + certFile + "\n" +
		"tls_key_file: " + keyFile + "\n" +
		"tokens:\n" +
		"  - name: r\n" +
		"    token_hash: " + tokHash + "\n" +
		"    scopes: [read]\n"
	if err := os.WriteFile(srvCfgPath, []byte(srvYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmdErrCh := make(chan error, 1)
	go func() {
		root := cli.NewRootCmd()
		root.SetArgs([]string{"server", "start", "--config", srvCfgPath, "--no-offload", "--json"})
		root.SetOut(pw)
		root.SetErr(io.Discard)
		err := root.ExecuteContext(ctx)
		_ = pw.Close()
		cmdErrCh <- err
	}()

	scanner := bufio.NewScanner(pr)
	if !scanner.Scan() {
		t.Fatalf("failed to read TLS startup line (err=%v)", <-cmdErrCh)
	}
	var startInfo struct {
		ListenAddr string `json:"listen_addr"`
		TLS        bool   `json:"tls"`
	}
	mustUnmarshalJSON(t, scanner.Text(), &startInfo)
	if !startInfo.TLS || startInfo.ListenAddr == "" {
		t.Fatalf("expected TLS=true and listen_addr, got %+v", startInfo)
	}

	// Verify HTTPS listener serves with our generated cert.
	certPEM, err := os.ReadFile(certFile)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certPEM) {
		t.Fatal("failed to parse generated cert")
	}
	tlsClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs: pool,
			},
		},
		Timeout: 3 * time.Second,
	}
	resp, err := tlsClient.Get("https://" + startInfo.ListenAddr + "/api/v1/health")
	if err != nil {
		t.Fatalf("HTTPS GET health: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HTTPS health status = %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-cmdErrCh:
		if err != nil {
			t.Fatalf("TLS server start shutdown error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("TLS server did not shut down within timeout")
	}
}

func TestCLIServerStartWithOffloadAndValidation(t *testing.T) {
	tmpDir := t.TempDir()
	_, tokHash, _ := server.GenerateToken()

	// Unencrypted offload target must fail fast on server start (when offload is enabled).
	plainCfgPath := filepath.Join(tmpDir, "plain-offload.yaml")
	plainYAML := "listen_addr: 127.0.0.1:0\n" +
		"data_dir: " + filepath.Join(tmpDir, "srv-plain") + "\n" +
		"tokens:\n" +
		"  - name: r\n" +
		"    token_hash: " + tokHash + "\n" +
		"    scopes: [read]\n" +
		"offload:\n" +
		"  - name: bad-plain\n" +
		"    remote:\n" +
		"      name: bad-plain\n" +
		"      type: local\n" +
		"      path: " + filepath.Join(tmpDir, "offload-plain") + "\n" +
		"      encrypt: false\n"
	if err := os.WriteFile(plainCfgPath, []byte(plainYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLI(t, "", "server", "start", "--config", plainCfgPath, "--json"); code == 0 || !strings.Contains(errOut, "encrypt") {
		t.Fatalf("expected server start to reject unencrypted offload target, got code=%d err=%s", code, errOut)
	}

	// Valid encrypted offload target with --listen / --data-dir overrides starts offload loop cleanly.
	cloudDEK, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	cloudKey := filepath.Join(tmpDir, "cloud.key")
	if err := crypto.SaveKeyFile(cloudKey, cloudDEK); err != nil {
		t.Fatal(err)
	}
	overrideDataDir := filepath.Join(tmpDir, "srv-override-data")
	offloadDir := filepath.Join(tmpDir, "offload-enc")
	encCfgPath := filepath.Join(tmpDir, "enc-offload.yaml")
	encYAML := "listen_addr: 127.0.0.1:9999\n" +
		"data_dir: " + filepath.Join(tmpDir, "unused-data") + "\n" +
		"tokens:\n" +
		"  - name: r\n" +
		"    token_hash: " + tokHash + "\n" +
		"    scopes: [read]\n" +
		"offload:\n" +
		"  - name: enc-local\n" +
		"    interval: 30ms\n" +
		"    remote:\n" +
		"      name: enc-local\n" +
		"      type: local\n" +
		"      path: " + offloadDir + "\n" +
		"      encrypt: true\n" +
		"      key_file: " + cloudKey + "\n"
	if err := os.WriteFile(encCfgPath, []byte(encYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmdErrCh := make(chan error, 1)
	go func() {
		root := cli.NewRootCmd()
		root.SetArgs([]string{"server", "start", "--config", encCfgPath, "--listen", "127.0.0.1:0", "--data-dir", overrideDataDir, "--json"})
		root.SetOut(pw)
		root.SetErr(io.Discard)
		err := root.ExecuteContext(ctx)
		_ = pw.Close()
		cmdErrCh <- err
	}()

	scanner := bufio.NewScanner(pr)
	if !scanner.Scan() {
		t.Fatalf("failed to read startup line (err=%v)", <-cmdErrCh)
	}
	var startInfo struct {
		ListenAddr     string `json:"listen_addr"`
		OffloadEnabled bool   `json:"offload_enabled"`
		OffloadTargets int    `json:"offload_targets"`
	}
	mustUnmarshalJSON(t, scanner.Text(), &startInfo)
	if !startInfo.OffloadEnabled || startInfo.OffloadTargets != 1 || startInfo.ListenAddr == "" {
		t.Fatalf("unexpected start info with offload: %+v", startInfo)
	}
	if _, err := os.Stat(filepath.Join(overrideDataDir, "repo.json")); err != nil {
		t.Fatalf("expected override data-dir repo.json to exist: %v", err)
	}

	// Wait briefly so at least one offload loop tick initializes offloadDir repo.json.
	deadline := time.Now().Add(2 * time.Second)
	initialized := false
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(offloadDir, "repo.json")); err == nil {
			initialized = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !initialized {
		cancel()
		t.Fatal("expected background offload loop to initialize encrypted target repo.json")
	}

	cancel()
	select {
	case err := <-cmdErrCh:
		if err != nil {
			t.Fatalf("server start with offload shutdown error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server start with offload did not shut down within timeout")
	}
}

func TestCLIServerShutdownTimeoutForcesClose(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	inHandler := make(chan struct{})
	releaseHandler := make(chan struct{})
	defer close(releaseHandler)

	httpSrv := &http.Server{
		Addr:              ln.Addr().String(),
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(inHandler)
			<-releaseHandler
			w.WriteHeader(http.StatusOK)
		}),
	}

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- httpSrv.Serve(ln)
	}()

	clientErrCh := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 5 * time.Second}
		resp, reqErr := client.Get("http://" + ln.Addr().String() + "/stalled")
		if resp != nil {
			_ = resp.Body.Close()
		}
		clientErrCh <- reqErr
	}()

	select {
	case <-inHandler:
	case <-time.After(2 * time.Second):
		t.Fatal("client request never reached stalled handler")
	}

	shutErr := cli.ShutdownHTTPServer(httpSrv, serveErrCh, 30*time.Millisecond)
	if !errors.Is(shutErr, context.DeadlineExceeded) {
		t.Fatalf("ShutdownHTTPServer error = %v, want context.DeadlineExceeded", shutErr)
	}

	// Forced httpSrv.Close() must immediately terminate the stalled active TCP connection
	// rather than leaving it open until the 5s client timeout.
	select {
	case reqErr := <-clientErrCh:
		if reqErr == nil {
			t.Fatal("expected stalled HTTP request to fail after forced server close, got nil")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("stalled active HTTP connection remained open after Shutdown timeout (expected forced Close)")
	}
}

func writeSelfSignedCert(t *testing.T, dir string) (certPath, keyPath string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	certPath = filepath.Join(dir, "server.crt")
	keyPath = filepath.Join(dir, "server.key")

	certOut, err := os.OpenFile(certPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := pem.Encode(certOut, &pem.Block{Type: "CERTIFICATE", Bytes: der}); err != nil {
		_ = certOut.Close()
		t.Fatal(err)
	}
	_ = certOut.Close()

	keyOut, err := os.OpenFile(keyPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := pem.Encode(keyOut, &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)}); err != nil {
		_ = keyOut.Close()
		t.Fatal(err)
	}
	_ = keyOut.Close()
	return certPath, keyPath
}
