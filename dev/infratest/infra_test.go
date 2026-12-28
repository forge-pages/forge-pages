// Package infratest tests infrastructure/ (the published Compose stack and fp-infra) and the dev Compose
// files. infrastructure/ is mirrored to its own repository, so its tests live here.
package infratest

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	infraDir = "../../infrastructure"
	// legacyDir is infrastructure/ as released in v0.3.0, the last release with Caddy in production.
	legacyDir = "testdata/v0.3.0"
	oldTag    = "v0.3.0"
	newTag    = "v1.0.0"
	nextTag   = "v1.0.1"

	guardMessage = "Follow the managed TLS upgrade guide"
	marker       = "FP_MANAGED_TLS_READY"
	apiKey       = "pk1_test"
	secretKey    = `sk1_te\st&key`
)

var realDocker, serverBin string

func TestMain(m *testing.M) {
	if os.Getenv(envFake) != "" {
		if err := fakeMain(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(func() int {
		docker, err := exec.LookPath("docker")
		if err == nil {
			err = exec.Command(docker, "compose", "version").Run()
		}
		if err != nil {
			if os.Getenv("CI") != "" {
				fmt.Fprintln(os.Stderr, "docker compose is required:", err)
				return 1
			}
			fmt.Println("skipping: docker compose isn't installed:", err)
			return 0
		}
		realDocker = docker

		tmp, err := os.MkdirTemp("", "infratest")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer func() { _ = os.RemoveAll(tmp) }()
		serverBin = filepath.Join(tmp, "forge-pages-server")
		if out, err := exec.Command("go", "build", "-o", serverBin, "../../server/cmd/forge-pages-server").CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "building the server: %v\n%s", err, out)
			return 1
		}
		return m.Run()
	}())
}

// host is a machine with a checkout of the Compose repository.
type host struct {
	t     *testing.T
	dir   string
	state string
	env   []string // exported in the operator's shell
}

// newHost clones a repository that has the old release, this tree and a later release as tags.
func newHost(t *testing.T, tag string) *host {
	t.Helper()
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "bin")
	upstream := filepath.Join(tmp, "upstream")
	h := &host{t: t, dir: filepath.Join(tmp, "forge-pages"), state: filepath.Join(tmp, "state.json")}
	h.env = []string{
		"PATH=" + bin + ":" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "DOCKER_CONFIG=" + os.Getenv("DOCKER_CONFIG"), "TMPDIR=" + tmp,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		"GORACE=atexit_sleep_ms=0", // The fake executables run synchronously dozens of times.
		envFake + "=1", envState + "=" + h.state, envRealDocker + "=" + realDocker, envServerBin + "=" + serverBin,
	}
	self, err := os.Executable()
	must(t, err)
	must(t, os.Mkdir(bin, 0o755))
	for _, name := range []string{"docker", "gpg"} {
		must(t, os.Symlink(self, filepath.Join(bin, name)))
	}
	must(t, state{}.save(h.state))

	must(t, os.Mkdir(upstream, 0o755))
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", upstream}, args...)...)
		cmd.Env = h.env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	release := func(tag string) {
		t.Helper()
		git("add", "-A")
		git("commit", "-q", "--allow-empty", "-m", tag)
		git("tag", tag)
	}
	git("init", "-q", "-b", "main")
	copyStack(t, legacyDir, upstream)
	release(oldTag)
	git("rm", "-q", "-r", ".")
	must(t, os.MkdirAll(upstream, 0o755)) // git removes an emptied directory
	copyStack(t, infraDir, upstream)
	release(newTag)
	release(nextTag)
	git("clone", "-q", upstream, h.dir)
	git("-C", h.dir, "checkout", "-q", tag)
	return h
}

// copyStack copies a stack without what fp-infra creates in it.
func copyStack(t *testing.T, from, to string) {
	t.Helper()
	entries, err := os.ReadDir(from)
	must(t, err)
	for _, e := range entries {
		if e.IsDir() || slices.Contains([]string{".env", "server.yml", "server.local.yml"}, e.Name()) {
			continue
		}
		info, err := e.Info()
		must(t, err)
		b, err := os.ReadFile(filepath.Join(from, e.Name()))
		must(t, err)
		must(t, os.WriteFile(filepath.Join(to, e.Name()), b, info.Mode()))
	}
}

// run runs fp-infra with stdin and returns its combined output.
func (h *host) run(stdin string, args ...string) (string, error) {
	h.t.Helper()
	cmd := exec.Command("./fp-infra", args...)
	cmd.Dir, cmd.Env, cmd.Stdin = h.dir, h.env, strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if strings.Contains(string(out), apiKey) || strings.Contains(string(out), secretKey) {
		h.t.Errorf("fp-infra %v printed a credential:\n%s", args, out)
	}
	return string(out), err
}

func (h *host) ok(stdin string, args ...string) string {
	h.t.Helper()
	out, err := h.run(stdin, args...)
	if err != nil {
		h.t.Fatalf("fp-infra %v: %v\n%s", args, err, out)
	}
	return out
}

func (h *host) fails(want, stdin string, args ...string) {
	h.t.Helper()
	out, err := h.run(stdin, args...)
	if err == nil || !strings.Contains(out, want) {
		h.t.Fatalf("fp-infra %v: got error %v, want one containing %q\n%s", args, err, want, out)
	}
}

func (h *host) read(name string) string {
	h.t.Helper()
	b, err := os.ReadFile(filepath.Join(h.dir, name))
	must(h.t, err)
	return string(b)
}

func (h *host) write(name, content string) {
	h.t.Helper()
	must(h.t, os.WriteFile(filepath.Join(h.dir, name), []byte(content), 0o600))
}

// envValue returns a value from .env, and whether the variable is there.
func (h *host) envValue(key string) (string, bool) {
	h.t.Helper()
	m := regexp.MustCompile(`(?m)^` + key + `=(.*)$`).FindStringSubmatch(h.read(".env"))
	if m == nil {
		return "", false
	}
	return m[1], true
}

func (h *host) noMarker() {
	h.t.Helper()
	if strings.Contains(h.read(".env"), marker) {
		h.t.Fatal("the managed TLS marker is in .env")
	}
}

func (h *host) loadState() state {
	h.t.Helper()
	s, err := loadState(h.state)
	must(h.t, err)
	return s
}

// running returns the running containers and the images they run.
func (h *host) running() map[string]string {
	h.t.Helper()
	got := map[string]string{}
	for _, c := range h.loadState().Running {
		got[c.Name] = c.Image
	}
	return got
}

func (h *host) wantRunning(want map[string]string) {
	h.t.Helper()
	if got := h.running(); !maps.Equal(got, want) {
		h.t.Fatalf("running containers: got %v, want %v", got, want)
	}
}

// startLegacy installs and starts the old release, as an operator had it before the upgrade.
func (h *host) startLegacy(extraEnv string) map[string]string {
	h.t.Helper()
	h.ok("pages.acme.test\nadmin@acme.test\n", "setup")
	h.write(".env", strings.Replace(h.read(".env"), "BACKUP_PASSPHRASE=", "BACKUP_PASSPHRASE=pass", 1)+extraEnv)
	h.ok("", "start")
	running := h.running()
	if len(running) != 2 || running["forge-pages-caddy"] == "" {
		h.t.Fatalf("the old stack isn't running: %v", running)
	}
	return running
}

func TestOldUpdaterLeavesRunningStackAlone(t *testing.T) {
	credentials := []string{"PORKBUN_API_KEY=" + apiKey, "PORKBUN_SECRET_API_KEY=" + secretKey}
	for name, tc := range map[string]struct {
		dotEnv string
		shell  []string
	}{
		"no credentials":           {},
		"credentials in .env":      {dotEnv: strings.Join(credentials, "\n") + "\n"},
		"credentials in the shell": {shell: credentials},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t, oldTag)
			before := h.startLegacy(tc.dotEnv)
			env, config := h.read(".env"), h.read("server.yml")
			h.env = append(h.env, tc.shell...)

			h.fails(guardMessage, "", "update", newTag)
			h.wantRunning(before)
			calls := h.loadState().Calls
			if last := calls[len(calls)-1]; !strings.HasPrefix(last, "run ") {
				t.Fatalf("compose did more than the backup: %v", calls)
			}
			h.noMarker()

			// The new script stops the operator too, and leads back to the old release.
			for _, args := range [][]string{{"start"}, {"update"}, {"stop"}, {"pull"}} {
				h.fails("managed TLS isn't set up", "", args...)
			}
			h.fails("older release is still running", "\n\n\n\n\n", "setup")
			h.wantRunning(before)
			if h.read(".env") != env || h.read("server.yml") != config {
				t.Fatal("a refused upgrade changed the configuration")
			}
			h.ok("", "checkout", oldTag)
			h.ok("", "stop")
			h.wantRunning(map[string]string{})
		})
	}
}

func TestFirstUpgradeAndRollback(t *testing.T) {
	h := newHost(t, oldTag)
	legacy := h.startLegacy("")
	h.write("server.yml", strings.Replace(h.read("server.yml"),
		"keep_deployments: 3", "keep_deployments: 7 # ours", 1))
	env, config := h.read(".env"), h.read("server.yml")
	h.ok("", "stop")
	h.ok("", "checkout", newTag)

	// Enter keeps the known domain, the address Caddy used and the derived zone.
	h.fails("the configuration isn't valid yet", "\n\n\n\n\n", "setup")
	h.noMarker()
	h.fails("managed TLS isn't set up", "", "start")
	h.fails("the configuration isn't valid yet", "\n\nother.test\n"+apiKey+"\n"+secretKey+"\n", "setup")
	h.noMarker()
	h.wantRunning(map[string]string{})

	h.ok("\n\nacme.test\n\n\n", "setup")
	if v, _ := h.envValue(marker); v != "true" {
		t.Fatalf("marker after a successful setup: %q", v)
	}
	for key, want := range map[string]string{"PORKBUN_API_KEY": apiKey, "PORKBUN_SECRET_API_KEY": secretKey} {
		if got, _ := h.envValue(key); got != want {
			t.Errorf("%s: got %q, want %q", key, got, want)
		}
	}
	got := h.read("server.yml")
	if !strings.HasPrefix(got, config) {
		t.Errorf("setup changed existing settings:\n%s", got)
	}
	for _, want := range []string{
		"\ntls:\n", "\n  email: admin@acme.test #", "\n    zone: acme.test #",
		"\n    api_key: ${PORKBUN_API_KEY}\n",
	} {
		if strings.Count(got, want) != 1 {
			t.Errorf("server.yml has %d of %q:\n%s", strings.Count(got, want), want, got)
		}
	}

	h.ok("", "start")
	managed := map[string]string{"forge-pages-forge-pages": h.model("prod.yml").Services["forge-pages"].Image}
	h.wantRunning(managed)
	h.ok("", "update", nextTag)
	h.wantRunning(managed)
	h.ok("", "tls", "status", "--json")
	calls := h.loadState().Calls
	if got, want := calls[len(calls)-1], "exec -T forge-pages forge-pages-server tls status --json"; got != want {
		t.Errorf("tls status ran %q, want %q", got, want)
	}
	h.fails("git pages tls retry", "", "tls", "retry")

	// Running setup again keeps everything, and a setup that fails withdraws the marker.
	good := h.read(".env")
	h.ok("\n\n\n\n\n", "setup")
	if h.read(".env") != good || h.read("server.yml") != got {
		t.Error("running setup again with the same answers changed the configuration")
	}
	h.fails("the configuration isn't valid yet", "\n\nother.test\n\n\n", "setup")
	h.noMarker()
	h.ok("\n\nacme.test\n\n\n", "setup")

	h.ok("", "stop")
	h.write(".env", env)
	h.write("server.yml", config)
	h.ok("", "checkout", oldTag)
	h.ok("", "start")
	h.wantRunning(legacy)
}

// A Caddy container left behind must not keep ports 80/443 from the server.
func TestStartRemovesLeftoverCaddy(t *testing.T) {
	h := newHost(t, newTag)
	h.ok(freshAnswers, "setup")
	s := h.loadState()
	s.Running = []container{{Name: "forge-pages-caddy", Project: "forge-pages"}, {Name: "other-caddy", Project: "other"}}
	must(t, s.save(h.state))
	h.ok("", "start")
	if got := h.running(); len(got) != 2 || got["forge-pages-forge-pages"] == "" || !contains(got, "other-caddy") {
		t.Fatalf("running containers: %v", got)
	}
}

const freshAnswers = "pages.acme.test\nadmin@acme.test\n\n" + apiKey + "\n" + secretKey + "\n"

func TestFreshSetup(t *testing.T) {
	h := newHost(t, newTag)
	if strings.Contains(h.read(".env.example"), marker) || strings.Contains(h.read("versions.env"), marker) {
		t.Fatal("the marker is in the shipped defaults")
	}
	h.fails("needs a contact address", "pages.acme.test\n\n", "setup")
	h.noMarker()
	h.ok(freshAnswers, "setup")
	got := h.read("server.yml")
	for _, want := range []string{
		"public_url: https://pages.acme.test\n", "base_domain: pages.acme.test\n",
		"  email: admin@acme.test #", "    zone: acme.test #",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("server.yml lacks %q:\n%s", want, got)
		}
	}
	if info, err := os.Stat(filepath.Join(h.dir, ".env")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf(".env mode: %v, %v", info.Mode(), err)
	}

	m := h.model("prod.yml")
	wantPorts(t, m, "forge-pages", ":80:8080/tcp", ":443:8443/tcp")
	if len(m.Services) != 1 {
		t.Errorf("production runs more than the server: %v", m.Services)
	}
	env := m.Services["forge-pages"].Environment
	if v := env["FORGE_PAGES_INTERNAL_LISTEN"]; v == nil || *v != "127.0.0.1:8081" {
		t.Error("the diagnostics listener isn't private")
	}
}

func TestHTTP3Publication(t *testing.T) {
	h := newHost(t, newTag)
	h.ok(freshAnswers, "setup")
	config, env := h.read("server.yml"), h.read(".env")
	for _, tc := range []struct {
		name, http3, urlSuffix, overrides, udp string
	}{
		{"enabled", "true", "", "", "443"},
		{"omitted", "", "", "", "443"},
		{"disabled", "false", "", "", ""},
		{"off", "off", "", "", ""},
		{"no", "No", "", "", ""},
		{"default false", "${ENABLE_HTTP3:-false}", "", "", ""},
		{"override default", "${ENABLE_HTTP3:-false}", "", "ENABLE_HTTP3=true", "443"},
		{"env false", "true", "", "FORGE_PAGES_TLS_HTTP3=false", ""},
		{"single quotes", "true", "", "FORGE_PAGES_TLS_HTTP3='false'", ""},
		{"double quotes", "true", "", `FORGE_PAGES_TLS_HTTP3="false"`, ""},
		{"env true", "false", "", "FORGE_PAGES_TLS_HTTP3='true'\nFORGE_PAGES_PUBLIC_URL='https://pages.acme.test:7443'", "7443"},
		{"port default", "true", ":${PORT:-9443}/base", "", "9443"},
		{"path", "true", ":9443/base", "", "9443"},
		{"query", "true", ":9443?q=:123", "", "9443"},
		{"fragment", "true", "#section:123", "", "443"},
		{"path without port", "true", "/base:123", "", "443"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := *h
			h.t = t
			setting := ""
			if tc.http3 != "" {
				setting = "http3: " + tc.http3
			}
			cfg := strings.Replace(config, "http3: true", setting, 1)
			h.write("server.yml", strings.Replace(cfg, "https://pages.acme.test", "https://pages.acme.test"+tc.urlSuffix, 1))
			h.write(".env", env+"\n"+tc.overrides+"\n")
			h.ok("", "config")
			want := []string{":80:8080/tcp", ":443:8443/tcp"}
			if tc.udp != "" {
				want = append(want, ":"+tc.udp+":8443/udp")
			}
			wantPublishedPorts(t, h.loadState().ServerPorts, "forge-pages", want...)
		})
	}
}

// An API host apart from the base domain, and settings that older setups kept in .env.
func TestSetupKeepsPublicURL(t *testing.T) {
	h := newHost(t, newTag)
	h.write("server.yml", strings.Replace(h.read("server.example.yml"),
		"public_url: https://pages.example.com", "public_url: https://api.acme.test", 1))
	h.ok(freshAnswers, "setup")
	if !strings.Contains(h.read("server.yml"), "public_url: https://api.acme.test\n") {
		t.Errorf("setup replaced a separate public_url:\n%s", h.read("server.yml"))
	}

	h = newHost(t, newTag)
	h.write("server.yml", strings.NewReplacer("public_url: https://pages.example.com", "public_url: ${PUBLIC_URL}",
		"base_domain: pages.example.com", "base_domain: ${BASE_DOMAIN}").Replace(h.read("server.example.yml")))
	h.write(".env", h.read(".env.example")+"PUBLIC_URL=https://old.acme.test\nBASE_DOMAIN=old.acme.test\n")
	h.ok("\nadmin@acme.test\n\n"+apiKey+"\n"+secretKey+"\n", "setup")
	if got := h.read("server.yml"); !strings.Contains(got, "public_url: https://old.acme.test\nbase_domain: old.acme.test\n") {
		t.Errorf("setup lost the domain from .env:\n%s", got)
	}
}

func TestLocalStack(t *testing.T) {
	h := newHost(t, newTag)
	h.fails("run ./fp-infra --local setup first", "", "--local", "start")
	h.ok("", "--local", "setup")
	h.noMarker()
	local := h.read("server.local.yml")
	if strings.Contains(local, "porkbun") || strings.Contains(local, "\ntls:") || !strings.Contains(local, "\nencryption_key:") {
		t.Fatalf("server.local.yml:\n%s", local)
	}
	m := h.model("local.yml")
	if m.Name != "forge-pages-local" {
		t.Errorf("project name %q isn't separate from production", m.Name)
	}
	wantPorts(t, m, "caddy", "127.0.0.1:80:80/tcp", "127.0.0.1:443:443/tcp")
	wantPorts(t, m, "forge-pages")
	t.Setenv(envServerBin, serverBin)
	if err := runServer(m.Services["forge-pages"], "check-config"); err != nil {
		t.Errorf("the server rejects the local configuration: %v", err)
	}
	h.ok("", "--local", "start")
	if got := h.running(); len(got) != 2 {
		t.Errorf("running containers: %v", got)
	}
	h.noMarker()
}

func TestDevComposeListensOnLoopback(t *testing.T) {
	for _, files := range [][]string{{"-f", "compose-dev.yml"}, {"-f", "compose-dev.yml", "-f", "compose-server.yml"}} {
		m, err := composeModel(realDocker, "../..", files...)
		must(t, err)
		wantPorts(t, m, "forge-pages-caddy", "127.0.0.1:80:80/tcp", "127.0.0.1:443:443/tcp")
		if _, ok := m.Services["forge-pages"]; ok {
			wantPorts(t, m, "forge-pages", "127.0.0.1:8080:8080/tcp")
		}
	}
}

func (h *host) model(overlay string) model {
	h.t.Helper()
	m, err := composeModel(realDocker, h.dir, "--env-file", "versions.env", "--env-file", ".env", "-f", "_base.yml", "-f", overlay)
	must(h.t, err)
	return m
}

func wantPorts(t *testing.T, m model, svc string, want ...string) {
	t.Helper()
	wantPublishedPorts(t, m.Services[svc].Ports, svc, want...)
}

func wantPublishedPorts(t *testing.T, ports []port, svc string, want ...string) {
	t.Helper()
	var got []string
	for _, p := range ports {
		got = append(got, p.String())
	}
	if !slices.Equal(got, want) {
		t.Errorf("ports of %s: got %v, want %v", svc, got, want)
	}
}

func contains(m map[string]string, key string) bool { _, ok := m[key]; return ok }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
