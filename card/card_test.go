package card

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/smallstep/pkcs7"
)

func TestNewCardId(t *testing.T) {
	format := regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$`)
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		id, err := NewCardId()
		if err != nil {
			t.Fatal(err)
		}
		if !format.MatchString(id) {
			t.Fatalf("id %q has the wrong format", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
}

func TestHexToRgb(t *testing.T) {
	got, err := hexToRgb("#0e395f")
	if err != nil || got != "rgb(14, 57, 95)" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := hexToRgb("blue"); err == nil {
		t.Fatal("expected an error for an invalid colour")
	}
}

func writePem(t *testing.T, path, typ string, der []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
}

// testAppleConfig creates a throwaway CA ("WWDR") and pass certificate, so signing can be tested end to end.
func testAppleConfig(t *testing.T) (*Config, *x509.Certificate) {
	t.Helper()
	dir := t.TempDir()

	caKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test WWDR"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDer, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDer)

	passKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	passTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "Pass Type ID: pass.de.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	}
	passDer, err := x509.CreateCertificate(rand.Reader, passTmpl, caCert, &passKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}

	writePem(t, filepath.Join(dir, "pass.pem"), "CERTIFICATE", passDer)
	writePem(t, filepath.Join(dir, "pass.key"), "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(passKey))
	// Apple ships the WWDR certificate as DER
	if err := os.WriteFile(filepath.Join(dir, "wwdr.cer"), caDer, 0600); err != nil {
		t.Fatal(err)
	}

	images := filepath.Join(dir, "images")
	_ = os.Mkdir(images, 0700)
	_ = os.WriteFile(filepath.Join(images, "icon.png"), []byte("icon"), 0600)
	_ = os.WriteFile(filepath.Join(images, "logo.png"), []byte("logo"), 0600)

	return &Config{
		OrganizationName: "Schwimmteam Erzgebirge e.V.",
		Description:      "Mitgliedsausweis",
		BackgroundColor:  "#0e395f",
		ForegroundColor:  "#ffffff",
		LabelColor:       "#fbc93d",
		InfoText:         "Bitte am Eingang vorzeigen.",
		Apple: AppleConfig{
			Enabled:             true,
			PassTypeIdentifier:  "pass.de.test",
			TeamIdentifier:      "ABCDE12345",
			CertificateFile:     filepath.Join(dir, "pass.pem"),
			KeyFile:             filepath.Join(dir, "pass.key"),
			WWDRCertificateFile: filepath.Join(dir, "wwdr.cer"),
			ImagesDir:           images,
		},
	}, caCert
}

func TestBuildApplePass(t *testing.T) {
	cfg, ca := testAppleConfig(t)
	signer, err := NewAppleSigner(cfg)
	if err != nil {
		t.Fatal(err)
	}

	raw, err := signer.BuildPass(Holder{CardId: "AB12-CD34-EF56", FirstName: "Max", LastName: "Mustermann"})
	if err != nil {
		t.Fatal(err)
	}

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		files[f.Name], _ = io.ReadAll(rc)
		rc.Close()
	}
	for _, name := range []string{"pass.json", "manifest.json", "signature", "icon.png", "logo.png"} {
		if _, ok := files[name]; !ok {
			t.Fatalf("%s missing from pass", name)
		}
	}

	// manifest covers every file except itself and the signature
	var manifest map[string]string
	if err := json.Unmarshal(files["manifest.json"], &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest) != len(files)-2 {
		t.Fatalf("manifest has %d entries, bundle has %d files", len(manifest), len(files))
	}
	for name, sum := range manifest {
		got := sha1.Sum(files[name])
		if hex.EncodeToString(got[:]) != sum {
			t.Fatalf("hash mismatch for %s", name)
		}
	}

	// detached signature over the manifest, chained to the WWDR certificate
	p7, err := pkcs7.Parse(files["signature"])
	if err != nil {
		t.Fatal(err)
	}
	p7.Content = files["manifest.json"]
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	if err := p7.VerifyWithChain(pool); err != nil {
		t.Fatalf("signature does not verify: %v", err)
	}

	var pass map[string]any
	if err := json.Unmarshal(files["pass.json"], &pass); err != nil {
		t.Fatal(err)
	}
	if pass["serialNumber"] != "AB12-CD34-EF56" || pass["backgroundColor"] != "rgb(14, 57, 95)" {
		t.Fatalf("unexpected pass.json: %s", files["pass.json"])
	}
	barcode := pass["barcodes"].([]any)[0].(map[string]any)
	if barcode["message"] != "AB12-CD34-EF56" || barcode["format"] != "PKBarcodeFormatQR" {
		t.Fatalf("unexpected barcode: %v", barcode)
	}
	if !strings.Contains(string(files["pass.json"]), "Max Mustermann") {
		t.Fatal("holder name missing")
	}
}

func TestAppleSignerRejectsEncryptedKey(t *testing.T) {
	cfg, _ := testAppleConfig(t)
	_ = os.WriteFile(cfg.Apple.KeyFile, []byte("-----BEGIN ENCRYPTED PRIVATE KEY-----\nAAAA\n-----END ENCRYPTED PRIVATE KEY-----\n"), 0600)
	if _, err := NewAppleSigner(cfg); err == nil || !strings.Contains(err.Error(), "encrypted") {
		t.Fatalf("expected encrypted key error, got %v", err)
	}
}

func TestGoogleSaveUrl(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	keyDer, _ := x509.MarshalPKCS8PrivateKey(key)
	sa, _ := json.Marshal(googleServiceAccount{
		ClientEmail: "wallet@test.iam.gserviceaccount.com",
		PrivateKey:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDer})),
	})
	saFile := filepath.Join(t.TempDir(), "sa.json")
	_ = os.WriteFile(saFile, sa, 0600)

	cfg := &Config{
		OrganizationName: "Schwimmteam Erzgebirge e.V.",
		BackgroundColor:  "#0e395f",
		Google: GoogleConfig{
			Enabled:            true,
			IssuerId:           "3388000000000000000",
			ClassSuffix:        "mitgliedsausweis",
			ServiceAccountFile: saFile,
			LogoUrl:            "https://example.org/logo.png",
		},
	}
	signer, err := NewGoogleSigner(cfg)
	if err != nil {
		t.Fatal(err)
	}

	url, err := signer.SaveUrl(Holder{CardId: "AB12-CD34-EF56", FirstName: "Max", LastName: "Mustermann"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(url, googleSaveUrl) {
		t.Fatalf("unexpected url %s", url)
	}

	token, err := jwt.Parse(strings.TrimPrefix(url, googleSaveUrl), func(*jwt.Token) (any, error) {
		return &key.PublicKey, nil
	})
	if err != nil || !token.Valid {
		t.Fatalf("token does not verify: %v", err)
	}
	claims := token.Claims.(jwt.MapClaims)
	if claims["aud"] != "google" || claims["typ"] != "savetowallet" || claims["iss"] != "wallet@test.iam.gserviceaccount.com" {
		t.Fatalf("unexpected claims: %v", claims)
	}
	object := claims["payload"].(map[string]any)["genericObjects"].([]any)[0].(map[string]any)
	if object["id"] != "3388000000000000000.AB12CD34EF56" || object["classId"] != "3388000000000000000.mitgliedsausweis" {
		t.Fatalf("unexpected ids: %v / %v", object["id"], object["classId"])
	}
	if object["barcode"].(map[string]any)["value"] != "AB12-CD34-EF56" {
		t.Fatal("barcode value wrong")
	}
}
