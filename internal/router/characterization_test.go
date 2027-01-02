package router

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

const currentContractSHA256 = "23a633329c636f3aed558464c85ecbb34739dbaf19954cd322ec192c8dc2a58b"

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
