package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jgabor/ktx/internal/benchcontract"
)

// checkoutPluginCapabilities renders the plugin identity fields an image
// built from root reports: the checkout's commit and package content hash.
func checkoutPluginCapabilities(t *testing.T, root string) string {
	t.Helper()
	commit, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Skipf("benchmark preflight needs a git checkout: %v", err)
	}
	digest, err := benchcontract.PluginFilesSHA256(filepath.Join(root, filepath.FromSlash(benchcontract.PluginSourceDir)), benchcontract.PluginFiles)
	if err != nil {
		t.Fatal(err)
	}
	return pluginCapabilities(strings.TrimSpace(string(commit)), digest)
}

func pluginCapabilities(commit, digest string) string {
	return fmt.Sprintf(`"ktx_commit":%q,"ktx_commit_modified":false,"opencode_plugin_package":%q,"opencode_plugin_commit":%q,"opencode_plugin_sha256":%q,"opencode_plugins":[%q]`, commit, benchcontract.PluginPackage, commit, digest, benchcontract.PluginSpec)
}

func TestReadBenchPluginIdentity(t *testing.T) {
	commit := strings.Repeat("d", 40)
	setup := func(t *testing.T) (string, string, string) {
		t.Helper()
		root := t.TempDir()
		install := filepath.Join(root, "opt", "opencode-plugin")
		if err := os.MkdirAll(install, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, content := range map[string]string{"package.json": `{"name":"` + benchcontract.PluginPackage + `"}`, "server.ts": "export {}\n"} {
			if err := os.WriteFile(filepath.Join(install, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		commitFile := filepath.Join(root, "opt", "opencode-plugin.commit")
		if err := os.WriteFile(commitFile, []byte(commit+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		config := filepath.Join(root, "config")
		if err := os.MkdirAll(filepath.Join(config, "opencode", "plugins"), 0o755); err != nil {
			t.Fatal(err)
		}
		spec := `{"plugin":["` + benchcontract.PluginSpec + `"]}`
		for _, name := range []string{"opencode.jsonc", "tui.json"} {
			if err := os.WriteFile(filepath.Join(config, "opencode", name), []byte(spec), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return config, install, commitFile
	}
	t.Run("one package from the binary's commit", func(t *testing.T) {
		config, install, commitFile := setup(t)
		identity, err := readBenchPluginIdentity(commit, "true", config, install, commitFile)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := benchcontract.PluginDirSHA256(install)
		if !identity.sameCommitPackage() || identity.PluginSHA256 != want || !identity.KTXCommitModified {
			t.Fatalf("identity = %+v", identity)
		}
	})
	t.Run("a binary without a stamped commit", func(t *testing.T) {
		config, install, commitFile := setup(t)
		identity, err := readBenchPluginIdentity("", "", config, install, commitFile)
		if err != nil {
			t.Fatal(err)
		}
		if identity.sameCommitPackage() || identity.KTXCommit != "" || identity.KTXCommitModified {
			t.Fatalf("identity = %+v", identity)
		}
	})
	t.Run("a generated plugin file is a second plugin", func(t *testing.T) {
		config, install, commitFile := setup(t)
		if err := os.WriteFile(filepath.Join(config, "opencode", "plugins", "ktx.ts"), []byte("export {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		identity, err := readBenchPluginIdentity(commit, "true", config, install, commitFile)
		if err != nil {
			t.Fatal(err)
		}
		if identity.sameCommitPackage() || len(identity.Plugins) != 2 {
			t.Fatalf("identity = %+v", identity)
		}
	})
	t.Run("a package from another commit", func(t *testing.T) {
		config, install, commitFile := setup(t)
		if err := os.WriteFile(commitFile, []byte(strings.Repeat("e", 40)), 0o644); err != nil {
			t.Fatal(err)
		}
		identity, err := readBenchPluginIdentity(commit, "true", config, install, commitFile)
		if err != nil {
			t.Fatal(err)
		}
		if identity.sameCommitPackage() {
			t.Fatalf("identity = %+v", identity)
		}
	})
	t.Run("an unreadable plugin list", func(t *testing.T) {
		config, install, commitFile := setup(t)
		if err := os.WriteFile(filepath.Join(config, "opencode", "opencode.jsonc"), []byte("// comment\n{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := readBenchPluginIdentity(commit, "true", config, install, commitFile); err == nil {
			t.Fatal("an unparsed plugin list was accepted")
		}
	})
}

// bench compare and bench rank compare the image with the checkout, so their
// manifests must never claim a match with the ktx binary.
func TestBenchCompareAndRankCheckTheCheckout(t *testing.T) {
	// Each command runs in its own process, because prices load once per process.
	if args := os.Getenv("KTX_TEST_BENCH_ARGS"); args != "" {
		runBenchWith(strings.Split(args, "\n"), Options{Format: FormatJSON}, os.Stdout, os.Stderr)
		return
	}
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		t.Setenv(key, filepath.Join(home, key))
	}
	t.Setenv("KTX_DB", "")
	if err := os.Unsetenv("KTX_DB"); err != nil {
		t.Fatal(err)
	}
	// A warm price cache keeps the run offline.
	prices := filepath.Join(home, "XDG_DATA_HOME", "ktx", "prices.json")
	if err := os.MkdirAll(filepath.Dir(prices), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prices, []byte(`{"openai":{"test":{"input":1,"output":1}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, path := range []string{"tools/bench/specs", "tools/bench/pipelines", "tools/bench/tasks", "tools/bench/contracts", "tools/bench/opencode-plugin"} {
		if err := os.CopyFS(filepath.Join(root, path), os.DirFS(filepath.Join(repo, path))); err != nil {
			t.Fatal(err)
		}
	}
	digest, err := benchcontract.PluginFilesSHA256(filepath.Join(root, filepath.FromSlash(benchcontract.PluginSourceDir)), benchcontract.PluginFiles)
	if err != nil {
		t.Fatal(err)
	}
	// A real git would follow the GIT_DIR that a git hook exports to the
	// repository being pushed, so the commands get a fake one.
	commit := strings.Repeat("a", 40)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\ncase \"$*\" in *' rev-parse '*) echo "+commit+";; *' status '*) ;; *) exit 99;; esac\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// The fake image passes preflight and fails every agent launch.
	docker := filepath.Join(t.TempDir(), "docker")
	capabilities := `{"ktx_version":"v1.2.3","opencode_version":"` + benchcontract.RuntimeVersion + `",` + pluginCapabilities(commit, digest) + `,"event_collector_contract":"` + benchcontract.ContractVersion + `","explicit_session_ownership":true,"serialized_callbacks":true,"complete_interval_lifecycle":true,"epoch_tracking":true,"strict_acknowledgements":true,"exact_model_step_identity":true,"retained_duplicate_callbacks":true,"accepted_model_step_projection":true,"callback_queue_continuation":true,"fail_closed_interval_validation":true,"preflight_before_auth":true,"normalized_kinds":["collector_open","model_step","retry","compaction","interruption","other"]}`
	script := "#!/bin/sh\ncase \"$1\" in\nimage) echo sha256:" + strings.Repeat("a", 64) + ";;\nrm) exit 0;;\nrun) case \" $* \" in *' --capabilities '*) echo '" + capabilities + "';; *) exit 99;; esac;;\nesac\n"
	if err := os.WriteFile(docker, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_BIN", docker)
	auth := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(auth, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"compare", "--target-valid", "1"},
		{"rank", "--rounds", "1", "--candidate", "conservative-a"},
	} {
		if err := os.RemoveAll(filepath.Join(root, ".ktx")); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--spec", "exact-match", "--task", "crossfile-nav", "--model", "openai/test", "--max-attempts", "2", "--auth", auth)
		command := exec.Command(os.Args[0], "-test.run=^TestBenchCompareAndRankCheckTheCheckout$")
		command.Dir = root
		command.Env = append(os.Environ(), "KTX_TEST_BENCH_ARGS="+strings.Join(args, "\n"))
		output, _ := command.CombinedOutput() // the failed launches decide the exit code
		manifests, err := filepath.Glob(filepath.Join(root, ".ktx", "experiments", "*", "manifest.json"))
		if err != nil || len(manifests) != 1 {
			t.Fatalf("%s manifests = %v err=%v output=%s", args[0], manifests, err, output)
		}
		data, err := os.ReadFile(manifests[0])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), `"opencode_plugin"`) || strings.Contains(string(data), "checked_against") {
			t.Errorf("%s manifest = %s", args[0], data)
		}
	}
}
