// Command store-sign creates a stable Ed25519 publisher key and signs an
// OpenTools catalog plus every package archive. The private key never leaves
// the local .publisher directory and is never printed.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cn-maul/OpenTools/sdk/registry"
)

type signaturePayload struct {
	Kind            string    `json:"kind"`
	Publisher       string    `json:"publisher"`
	PublicKey       string    `json:"publicKey"`
	SHA256          string    `json:"sha256"`
	Source          string    `json:"source"`
	SchemaVersion   int       `json:"schemaVersion,omitempty"`
	GeneratedAt     time.Time `json:"generatedAt,omitempty"`
	ToolID          string    `json:"toolId,omitempty"`
	Version         string    `json:"version,omitempty"`
	Platform        string    `json:"platform,omitempty"`
	ProtocolVersion int       `json:"protocolVersion,omitempty"`
}

type signatureDocument struct {
	signaturePayload
	Signature string `json:"signature"`
}

type signerOutput struct {
	Publisher         string   `json:"publisher"`
	PublicKey         string   `json:"publicKey"`
	Fingerprint       string   `json:"fingerprint"`
	CatalogSignature  string   `json:"catalogSignature"`
	PackageSignatures []string `json:"packageSignatures"`
}

func main() {
	publisher := flag.String("publisher", "opentool-kit", "publisher name stored in signatures")
	keyPath := flag.String("key", filepath.Join(".publisher", "ed25519.key"), "private key path")
	catalogPath := flag.String("catalog", filepath.Join("store", "catalog.json"), "catalog path")
	catalogSource := flag.String("catalog-source", "", "exact catalog source expected by the host")
	packageBase := flag.String("package-base", "", "package base directory or URL")
	flag.Parse()

	if strings.TrimSpace(*publisher) == "" {
		fatal(errors.New("publisher is required"))
	}
	privateKey, publicKey, fingerprint, err := loadOrCreateKey(*keyPath)
	if err != nil {
		fatal(err)
	}
	publicKeyText := base64.RawStdEncoding.EncodeToString(publicKey)

	catalogBytes, err := os.ReadFile(*catalogPath)
	if err != nil {
		fatal(err)
	}
	var catalog registry.PackageCatalog
	if err := json.Unmarshal(catalogBytes, &catalog); err != nil {
		fatal(fmt.Errorf("parse catalog: %w", err))
	}
	if catalog.GeneratedAt.IsZero() {
		catalog.GeneratedAt = time.Now().UTC()
	}
	catalog.SchemaVersion = 2
	for i := range catalog.Tools {
		catalog.Tools[i].Publisher = *publisher
		catalog.Tools[i].KeyFingerprint = fingerprint
	}
	catalogBytes, err = json.MarshalIndent(catalog, "", "  ")
	if err != nil {
		fatal(err)
	}
	catalogBytes = append(catalogBytes, '\n')
	if err := os.WriteFile(*catalogPath, catalogBytes, 0o600); err != nil {
		fatal(err)
	}

	resolvedCatalogSource := *catalogSource
	if strings.TrimSpace(resolvedCatalogSource) == "" {
		if strings.HasPrefix(*packageBase, "http://") || strings.HasPrefix(*packageBase, "https://") || strings.HasPrefix(*packageBase, "file://") {
			resolvedCatalogSource = resolveRemote(*packageBase, "catalog.json")
		} else {
			resolvedCatalogSource, err = filepath.Abs(*catalogPath)
			if err != nil {
				fatal(err)
			}
		}
	}
	catalogPayload := signaturePayload{
		Kind:          "catalog",
		Publisher:     *publisher,
		PublicKey:     publicKeyText,
		SHA256:        sha256Hex(catalogBytes),
		Source:        resolvedCatalogSource,
		SchemaVersion: catalog.SchemaVersion,
		GeneratedAt:   catalog.GeneratedAt,
	}
	catalogSignaturePath := *catalogPath + ".sig"
	if err := writeSignature(catalogSignaturePath, privateKey, catalogPayload); err != nil {
		fatal(err)
	}

	resolvedPackageBase := *packageBase
	if strings.TrimSpace(resolvedPackageBase) == "" {
		resolvedPackageBase = filepath.Dir(*catalogPath)
	}
	packageSignatures := make([]string, 0, len(catalog.Tools))
	for _, item := range catalog.Tools {
		reference := strings.TrimSpace(item.DownloadURL)
		if reference == "" {
			fatal(errors.New("catalog tool has an empty downloadUrl"))
		}
		archivePath, source, err := resolvePackage(resolvedPackageBase, reference, filepath.Dir(*catalogPath))
		if err != nil {
			fatal(err)
		}
		data, err := os.ReadFile(archivePath)
		if err != nil {
			fatal(fmt.Errorf("read package %s: %w", archivePath, err))
		}
		payload := signaturePayload{
			Kind:            "package",
			Publisher:       *publisher,
			PublicKey:       publicKeyText,
			SHA256:          sha256Hex(data),
			Source:          source,
			ToolID:          item.Definition.ID,
			Version:         item.Definition.Version,
			Platform:        item.Platform,
			ProtocolVersion: item.ProtocolVersion,
		}
		signaturePath := archivePath + ".sig"
		if err := writeSignature(signaturePath, privateKey, payload); err != nil {
			fatal(err)
		}
		packageSignatures = append(packageSignatures, signaturePath)
	}

	output := signerOutput{
		Publisher:         *publisher,
		PublicKey:         publicKeyText,
		Fingerprint:       fingerprint,
		CatalogSignature:  catalogSignaturePath,
		PackageSignatures: packageSignatures,
	}
	if err := json.NewEncoder(os.Stdout).Encode(output); err != nil {
		fatal(err)
	}
}

func loadOrCreateKey(path string) (ed25519.PrivateKey, ed25519.PublicKey, string, error) {
	if data, err := os.ReadFile(path); err == nil {
		block, _ := pem.Decode(data)
		if block == nil || block.Type != "PRIVATE KEY" {
			return nil, nil, "", errors.New("publisher key is not a PKCS#8 PEM private key")
		}
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, nil, "", fmt.Errorf("parse publisher key: %w", err)
		}
		privateKey, ok := key.(ed25519.PrivateKey)
		if !ok {
			return nil, nil, "", errors.New("publisher key is not Ed25519")
		}
		publicKey := privateKey.Public().(ed25519.PublicKey)
		return privateKey, publicKey, fingerprint(publicKey), nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, "", err
	}

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return nil, nil, "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, nil, "", err
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return nil, nil, "", err
	}
	return privateKey, publicKey, fingerprint(publicKey), nil
}

func writeSignature(path string, privateKey ed25519.PrivateKey, payload signaturePayload) error {
	encodedPayload, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	signature := ed25519.Sign(privateKey, encodedPayload)
	document := signatureDocument{signaturePayload: payload, Signature: base64.RawStdEncoding.EncodeToString(signature)}
	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o600)
}

func resolvePackage(base, reference, catalogDir string) (string, string, error) {
	if strings.HasPrefix(base, "http://") || strings.HasPrefix(base, "https://") || strings.HasPrefix(base, "file://") {
		source := resolveRemote(base, reference)
		archivePath := filepath.Join(catalogDir, filepath.FromSlash(reference))
		return archivePath, source, nil
	}
	absoluteBase, err := filepath.Abs(base)
	if err != nil {
		return "", "", err
	}
	archivePath := filepath.Join(absoluteBase, filepath.FromSlash(reference))
	return archivePath, archivePath, nil
}

func resolveRemote(base, reference string) string {
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(reference, "/")
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func fingerprint(key ed25519.PublicKey) string {
	return sha256Hex(key)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "store-sign:", err)
	os.Exit(1)
}
