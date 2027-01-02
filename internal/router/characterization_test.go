package router

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

const currentContractSHA256 = "ae0d226d47f5fc0789070faf05f5039a7d7ef606629629c0cde75dca06b24f7d"

// The example config is a documented contract, including its routes, so every
// change to it has to be acknowledged here.
func TestExampleConfigContract(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "ktx.example.toml"))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	if got := hex.EncodeToString(digest[:]); got != currentContractSHA256 {
		t.Fatalf("ktx.example.toml sha256 = %s, want %s", got, currentContractSHA256)
	}
}
