package router

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

const currentContractSHA256 = "7f97ded4049d7970173059b433bf4fb97d734031556708b3f6e881e590a92a5b"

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
