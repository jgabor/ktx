package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jgabor/ktx/internal/testjs"
)

func TestOpencodeEnvelopeLocalCLI(t *testing.T) {
	binary := os.Getenv("KTX_ADAPTER_CLI")
	if binary == "" {
		t.Skip("set KTX_ADAPTER_CLI to the locally built binary")
	}
	node := testjs.Runtime(t, "node", true)
	for _, input := range []string{"", "unchanged", "{\n  \"hello\": \"world\"\n}"} {
		t.Run(strconv.Quote(input), func(t *testing.T) {
			root := t.TempDir()
			testjs.WriteModulePackage(t, root)
			for _, key := range []string{"HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "TMPDIR"} {
				path := filepath.Join(root, key)
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv(key, path)
			}
			t.Setenv("KTX_SESSION_ID", "")
			t.Setenv("KTX_COLLECTION_ID", "")
			t.Setenv("KTX_BENCH_COLLECTOR_MODE", "")
			t.Setenv("PATH", filepath.Dir(binary)+string(os.PathListSeparator)+os.Getenv("PATH"))
			config := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "ktx")
			if err := os.Mkdir(config, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(config, "ktx.toml"), []byte("[pipeline.default]\nstages = [\"json-compact\"]\nrecover_footer = false\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			testjs.WriteOpenCodePlugins(t, root)
			want := input
			if input != "" && input != "unchanged" {
				want = `{"hello":"world"}`
			}
			driver := `import plugin from "./server.ts"
import host from "./host.ts"
const hooks = await host(plugin)
const output = await hooks.tool(` + strconv.Quote(input) + `, "read")
if (output !== ` + strconv.Quote(want) + `) throw new Error(output)
await hooks.cleanup()
console.log("delivery verified")
`
			path := filepath.Join(root, "driver.ts")
			if err := os.WriteFile(path, []byte(driver), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(node, testjs.DisableExperimentalWarning, path)
			cmd.Dir = root
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil || stderr.Len() != 0 || stdout.String() != "delivery verified\n" {
				t.Fatalf("delivery: %v stdout=%s stderr=%s", err, &stdout, &stderr)
			}
		})
	}
}
