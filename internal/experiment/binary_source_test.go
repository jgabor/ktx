package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jgabor/ktx/internal/benchcontract"
	"github.com/jgabor/ktx/internal/version"
)

// testBinary returns a binary and a fake image built from the same source.
func testBinary(t *testing.T, source version.Source) (*BinarySource, *fakeExecutor) {
	t.Helper()
	binary := &BinarySource{Source: source, PluginFiles: map[string][]byte{"collector.ts": []byte("export {}\n"), "package.json": []byte("{}\n"), "server.ts": []byte("export {}\n")}}
	digests := map[string]string{}
	for name, data := range binary.PluginFiles {
		digests[name] = sha256Bytes(data)
	}
	digest, err := benchcontract.PluginListingSHA256(digests)
	if err != nil {
		t.Fatal(err)
	}
	return binary, &fakeExecutor{sessions: map[string]string{}, imagePluginSHA256: digest, imageVersion: source.Release}
}

// withoutGit fails every git command.
func withoutGit(fake *fakeExecutor) CommandExecutor {
	return responseExecutor(func(ctx context.Context, command Command) (CommandResult, error) {
		if command.Args[0] == "git" {
			return CommandResult{}, errors.New("git must not run without a checkout")
		}
		return fake.Run(ctx, command)
	})
}

func TestPreflightComparesImageWithBinary(t *testing.T) {
	const release = "v1.2.3"
	for _, tc := range []struct {
		name      string
		source    version.Source
		configure func(*fakeExecutor)
		reasons   string
		cause     string
	}{
		{"release", version.Source{Release: release}, nil, "", ""},
		// The image's commit is recorded, but a released binary cannot check it.
		{"release from another commit", version.Source{Release: release}, func(f *fakeExecutor) { f.imageCommit = strings.Repeat("b", 40) }, "", ""},
		{"commit", version.Source{Commit: testCommit}, nil, "", ""},
		{"other release", version.Source{Release: release}, func(f *fakeExecutor) { f.imageVersion = "v1.2.4" }, "ktx_release_mismatch", "the image reports ktx v1.2.4"},
		{"other commit", version.Source{Commit: testCommit}, func(f *fakeExecutor) { f.imageCommit = strings.Repeat("b", 40) }, "plugin_commit_mismatch", testCommit},
		{"incompatible image", version.Source{Release: release}, func(f *fakeExecutor) { f.opencodeIdentity = "1.0.0" }, "runtime_or_event_contract_mismatch", "--branch v1.2.3"},
		{"other plugin", version.Source{Release: release}, func(f *fakeExecutor) { f.imagePluginSHA256 = strings.Repeat("b", 64) }, "plugin_hash_mismatch", "--branch v1.2.3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binary, fake := testBinary(t, tc.source)
			if tc.configure != nil {
				tc.configure(fake)
			}
			report, _, err := (&Runner{Executor: withoutGit(fake)}).preflightPrepared(context.Background(), CompareOptions{RepoRoot: t.TempDir(), Image: "image", DockerBin: "docker", Binary: binary})
			if err != nil || report.Eligible != (tc.reasons == "") || strings.Join(report.Reasons, ",") != tc.reasons || !strings.Contains(report.failure(), tc.cause) {
				t.Fatalf("report=%+v failure=%q err=%v", report, report.failure(), err)
			}
			if tc.reasons != "" && !strings.Contains(report.failure(), "run this command again") {
				t.Fatalf("failure has no next step: %q", report.failure())
			}
		})
	}
	t.Run("modified image", func(t *testing.T) {
		binary, _ := testBinary(t, version.Source{Release: release})
		source, err := binary.pluginSource()
		if err != nil {
			t.Fatal(err)
		}
		got := binary.mismatches(source, benchmarkCapabilities{KTXVersion: release, PluginSHA256: source.sha256, KTXCommitModified: true})
		if strings.Join(got, ",") != "image_source_modified" {
			t.Fatalf("reasons = %v", got)
		}
	})
	for name, source := range map[string]version.Source{"no source": {}, "modified": {Commit: testCommit, Modified: true}} {
		t.Run(name, func(t *testing.T) {
			binary, _ := testBinary(t, source)
			forbidden := &forbiddenExecutor{}
			report, _, err := (&Runner{Executor: forbidden}).preflightPrepared(context.Background(), CompareOptions{RepoRoot: t.TempDir(), Image: "image", DockerBin: "docker", Binary: binary})
			if err != nil || strings.Join(report.Reasons, ",") != "ktx_source_unavailable" || forbidden.calls != 0 || !strings.Contains(report.failure(), "go install") {
				t.Fatalf("report=%+v failure=%q calls=%d err=%v", report, report.failure(), forbidden.calls, err)
			}
		})
	}
}

func TestValidationChecksBinaryIdentity(t *testing.T) {
	checkout := produceEntryArchive(t, "exact-match", false, false)
	data, err := os.ReadFile(filepath.Join(checkout, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "checked_against") {
		t.Fatal("a comparison with the checkout recorded checked_against")
	}

	archives := map[string]string{"checkout": checkout}
	for against, source := range map[string]version.Source{checkedAgainstRelease: {Release: "v1.2.3"}, checkedAgainstCommit: {Commit: testCommit}} {
		binary, fake := testBinary(t, source)
		archives[against] = produceEntryArchiveBinary(t, "binary-control", "exact-match", false, false, 0, binary, withoutGit(fake))
		report, err := ValidateExperiment(archives[against])
		if err != nil || report["valid"] != true || report["plugin_identity"] != against+"_and_content_hash" {
			t.Fatalf("%s archive report = %v err=%v", against, report, err)
		}
	}

	for _, tc := range []struct {
		name, archive, want string
		change              func(manifest, plugin, repository map[string]any)
	}{
		{"checkout claims a release", "checkout", "records repository state", func(_, plugin, _ map[string]any) { plugin["checked_against"] = checkedAgainstRelease }},
		{"checkout claims a commit", "checkout", "records repository state", func(_, plugin, _ map[string]any) { plugin["checked_against"] = checkedAgainstCommit }},
		{"release drops the claim", checkedAgainstRelease, "does not match the repository commit", func(_, plugin, _ map[string]any) { delete(plugin, "checked_against") }},
		{"release with a repository commit", checkedAgainstRelease, "records repository state", func(_, plugin, repository map[string]any) { repository["commit"] = plugin["commit"] }},
		{"release with a dirty flag", checkedAgainstRelease, "records repository state", func(_, _, repository map[string]any) { repository["dirty"] = false }},
		{"release with a dev image", checkedAgainstRelease, "reports none", func(manifest, _, _ map[string]any) { manifest["identities"].(map[string]any)["ktx"] = "dev" }},
		{"modified image", checkedAgainstCommit, "modified source", func(_, plugin, _ map[string]any) { plugin["modified"] = true }},
		{"unknown claim", checkedAgainstCommit, "unsupported checked_against", func(_, plugin, _ map[string]any) { plugin["checked_against"] = "trust_me" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "archive")
			if err := copyTree(archives[tc.archive], dir, nil); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "manifest.json")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var manifest map[string]any
			if err := json.Unmarshal(data, &manifest); err != nil {
				t.Fatal(err)
			}
			tc.change(manifest, manifest["opencode_plugin"].(map[string]any), manifest["repository"].(map[string]any))
			if err := WriteJSON(path, manifest); err != nil {
				t.Fatal(err)
			}
			if _, err := ValidateExperiment(dir); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
