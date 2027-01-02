package router

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

const currentContractSHA256 = "549f51a644a8b7b9fab51160b07f5d182283727ac18a9c4c2675c412a9bf17c3"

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
