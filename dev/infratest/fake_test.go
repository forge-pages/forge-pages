package infratest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// The test binary doubles as the `docker` and `gpg` that fp-infra finds on its PATH. Compose files are
// resolved by the real `docker compose config`, which needs no daemon. Everything that would reach the
// daemon only changes the state file, so the tests never touch containers on this machine.
const (
	envFake       = "INFRATEST_FAKE"        // set: act as the program in argv[0]
	envState      = "INFRATEST_STATE"       // path of the state file
	envRealDocker = "INFRATEST_REAL_DOCKER" // the real docker CLI
	envServerBin  = "INFRATEST_SERVER"      // forge-pages-server built from this tree
)

type container struct {
	Name    string            `json:"name"`
	Project string            `json:"project"`
	Image   string            `json:"image"`
	Labels  map[string]string `json:"labels"`
}

type state struct {
	ServerPorts []port      `json:"server_ports"`
	Running     []container `json:"running"`
	Calls       []string    `json:"calls"` // compose subcommands that passed interpolation
}

func loadState(path string) (s state, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

func (s state) save(path string) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

type service struct {
	Image       string             `json:"image"`
	Labels      map[string]string  `json:"labels"`
	Environment map[string]*string `json:"environment"`
	Ports       []port             `json:"ports"`
	Volumes     []struct {
		Source string `json:"source"`
		Target string `json:"target"`
	} `json:"volumes"`
}

type port struct {
	HostIP    string `json:"host_ip"`
	Target    int    `json:"target"`
	Published string `json:"published"`
	Protocol  string `json:"protocol"`
}

func (p port) String() string {
	return fmt.Sprintf("%s:%s:%d/%s", p.HostIP, p.Published, p.Target, p.Protocol)
}

type model struct {
	Name     string             `json:"name"`
	Services map[string]service `json:"services"`
}

// composeModel resolves Compose files with the real Compose.
func composeModel(docker, dir string, args ...string) (m model, err error) {
	cmd := exec.Command(docker, slices.Concat([]string{"compose"}, args, []string{"config", "--format", "json"})...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return m, errors.New(strings.TrimSpace(stderr.String()))
	}
	return m, json.Unmarshal(out, &m)
}

func fakeMain() error {
	if filepath.Base(os.Args[0]) == "gpg" {
		return fakeGPG(os.Args[1:])
	}
	path := os.Getenv(envState)
	s, err := loadState(path)
	if err != nil {
		return err
	}
	args := os.Args[1:]
	switch args[0] {
	case "ps":
		return s.dockerPS(args[1:])
	case "rm":
		return nil
	case "cp": // docker cp <container>:<path> <dest>
		if err := os.Mkdir(args[2], 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(args[2], "forge-pages.db"), []byte("db"), 0o600)
	case "compose":
		if err := s.compose(args[1:]); err != nil {
			return err
		}
		return s.save(path)
	}
	return fmt.Errorf("unexpected docker command: %q", args)
}

// dockerPS understands exactly the call in fp-infra's legacy_containers.
func (s state) dockerPS(args []string) error {
	if len(args) != 4 || args[0] != "--filter" || args[2] != "--format" {
		return fmt.Errorf("unexpected docker ps: %q", args)
	}
	project, ok := strings.CutPrefix(args[1], "label=com.docker.compose.project=")
	if !ok || args[3] != `{{.Names}} {{.Label "forge-pages.managed-tls"}}` {
		return fmt.Errorf("unexpected docker ps: %q", args)
	}
	for _, c := range s.Running {
		if c.Project == project {
			fmt.Println(c.Name, c.Labels["forge-pages.managed-tls"])
		}
	}
	return nil
}

func (s *state) compose(args []string) error {
	var files []string
	for len(args) > 1 && strings.HasPrefix(args[0], "-") {
		files = append(files, args[0], args[1])
		args = args[2:]
	}
	m, err := composeModel(os.Getenv(envRealDocker), ".", files...)
	if err != nil {
		return err // Compose interpolates the whole project before every subcommand
	}
	s.ServerPorts = m.Services["forge-pages"].Ports
	s.Calls = append(s.Calls, strings.Join(args, " "))
	switch args[0] {
	case "config":
		fmt.Printf("name: %s\nservices: {}\n", m.Name)
	case "stop":
		s.Running = slices.DeleteFunc(s.Running, func(c container) bool { return c.Project == m.Name })
	case "up":
		s.Running = slices.DeleteFunc(s.Running, func(c container) bool {
			if c.Project != m.Name {
				return false
			}
			_, defined := m.Services[strings.TrimPrefix(c.Name, m.Name+"-")]
			return defined || slices.Contains(args, "--remove-orphans")
		})
		for name, svc := range m.Services {
			s.Running = append(s.Running, container{m.Name + "-" + name, m.Name, svc.Image, svc.Labels})
		}
	case "run":
		if slices.Contains(args, "check-config") {
			return runServer(m.Services["forge-pages"], "check-config")
		}
	}
	return nil
}

// runServer runs the real server binary with what Compose would give the container.
func runServer(svc service, args ...string) error {
	cmd := exec.Command(os.Getenv(envServerBin), args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	for k, v := range svc.Environment {
		if v == nil {
			continue
		}
		if k == "FORGE_PAGES_CONFIG" {
			for _, vol := range svc.Volumes {
				if vol.Target == *v {
					v = &vol.Source
				}
			}
		}
		cmd.Env = append(cmd.Env, k+"="+*v)
	}
	return cmd.Run()
}

// fakeGPG passes data through unencrypted.
func fakeGPG(args []string) error {
	if i := slices.Index(args, "-o"); i >= 0 {
		out, err := os.Create(args[i+1])
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, os.Stdin); err != nil {
			return err
		}
		return out.Close()
	}
	return fmt.Errorf("unexpected gpg: %q", args)
}
