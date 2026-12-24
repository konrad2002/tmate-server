package card

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/smallstep/pkcs7"
)

func TestNormalizeCardId(t *testing.T) {
	cases := map[string]string{
		"ABCD-EFGH-JKMN":   "ABCD-EFGH-JKMN",
		"abcd efgh jkmn":   "ABCD-EFGH-JKMN",
		"ABCDEFGHJKMN":     "ABCD-EFGH-JKMN",
		" o1il-0000-1111 ": "0111-0000-1111",
	}
	for in, want := range cases {
		got, ok := NormalizeCardId(in)
		if !ok || got != want {
			t.Errorf("NormalizeCardId(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "ABCD-EFGH-JKM", "ABCD-EFGH-JKMNP", "ABCD-EFGH-JKMU", "https://example.org"} {
		if got, ok := NormalizeCardId(in); ok {
			t.Errorf("NormalizeCardId(%q) = %q, want rejected", in, got)
		}
	}
}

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
		OrganizationName: "Mein Verein e.V.",
		Description:      "Mitgliedsausweis",
		LogoText:         "Mein Verein Mitgliedsausweis",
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

	issued := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local)
	raw, err := signer.BuildPass(Holder{
		CardId: "AB12-CD34-EF56", FirstName: "Max", LastName: "Mustermann", IssuedAt: issued,
		Details: []Detail{
			{Key: "geburtsdatum", Label: "Geburtstag", Value: "12.04.2012", Front: true},
			{Key: "trainingsgruppe", Label: "Trainingsgruppe", Value: "Talente", Front: true},
			{Key: "mitgliedsnummer", Label: "Mitglieds-Nr.", Value: "1234", Front: false},
		},
	})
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
	if pass["serialNumber"] != "AB12-CD34-EF56" || pass["backgroundColor"] != "rgb(14, 57, 95)" || pass["logoText"] != "Mein Verein Mitgliedsausweis" {
		t.Fatalf("unexpected pass.json: %s", files["pass.json"])
	}
	barcode := pass["barcodes"].([]any)[0].(map[string]any)
	if barcode["message"] != "AB12-CD34-EF56" || barcode["format"] != "PKBarcodeFormatQR" {
		t.Fatalf("unexpected barcode: %v", barcode)
	}
	front := pass["generic"].(map[string]any)
	fieldValues := func(key string) []string {
		var values []string
		for _, f := range front[key].([]any) {
			values = append(values, f.(map[string]any)["value"].(string))
		}
		return values
	}
	if _, ok := front["headerFields"]; ok {
		t.Fatal("header field would take the space of the logo text")
	}
	if got := fieldValues("primaryFields"); len(got) != 1 || got[0] != "Max Mustermann" {
		t.Fatalf("primary fields: %v", got)
	}
	// only front fields, in config order
	if got := fieldValues("secondaryFields"); len(got) != 2 || got[0] != "12.04.2012" || got[1] != "Talente" {
		t.Fatalf("secondary fields: %v", got)
	}
	if _, ok := front["auxiliaryFields"]; ok {
		t.Fatal("iOS drops the auxiliary row next to a square barcode")
	}
	// every detail, the card id and the issue date are on the back
	back := strings.Join(fieldValues("backFields"), "|")
	for _, want := range []string{"12.04.2012", "Talente", "1234", "AB12-CD34-EF56", "24.12.2026"} {
		if !strings.Contains(back, want) {
			t.Fatalf("back fields %q miss %q", back, want)
		}
	}
	if barcode["altText"] != "AB12-CD34-EF56" {
		t.Fatalf("card id missing under the QR code: %v", barcode)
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

func TestLoadConfigLimitsFrontFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wallet.json")
	write := func(fields string) {
		_ = os.WriteFile(path, []byte(`{"member_fields": [`+fields+`]}`), 0600)
	}

	write(`{"field":"a"},{"field":"b"},{"field":"c"},{"field":"d"},{"field":"e","front":false}`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MemberFields[0].OnFront() != true || cfg.MemberFields[4].OnFront() != false {
		t.Fatal("front default wrong")
	}

	write(`{"field":"a"},{"field":"b"},{"field":"c"},{"field":"d"},{"field":"e"}`)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("expected an error for 5 front fields")
	}

	write(`{"label":"no field"}`)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("expected an error for a missing field name")
	}
}

func TestPassWebService(t *testing.T) {
	cfg, _ := testAppleConfig(t)
	signer, err := NewAppleSigner(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := Holder{CardId: "AB12-CD34-EF56", FirstName: "Max", LastName: "Mustermann", AuthToken: "secret-token-1234567890"}

	// without a web service URL the pass has no update service
	raw, _ := signer.passJson(h)
	if strings.Contains(string(raw), "webServiceURL") || strings.Contains(string(raw), "secret-token") {
		t.Fatalf("unexpected web service in %s", raw)
	}

	cfg.Apple.WebServiceURL = "https://tmate.example.org/api/v1/wallet/apple"
	raw, _ = signer.passJson(h)
	var pass map[string]any
	_ = json.Unmarshal(raw, &pass)
	if pass["webServiceURL"] != cfg.Apple.WebServiceURL || pass["authenticationToken"] != "secret-token-1234567890" {
		t.Fatalf("web service missing: %s", raw)
	}

	// the content hash follows what the pass shows
	before, _ := signer.ContentHash(h)
	again, _ := signer.ContentHash(h)
	h.LastName = "Musterfrau"
	after, _ := signer.ContentHash(h)
	if before != again || before == after {
		t.Fatalf("content hash not stable or not sensitive: %s %s %s", before, again, after)
	}
}

func TestApplePusher(t *testing.T) {
	var gotTopic, gotPath, gotProto string
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTopic, gotPath, gotProto = r.Header.Get("apns-topic"), r.URL.Path, r.Proto
		switch r.URL.Path {
		case "/3/device/ok":
			w.WriteHeader(http.StatusOK)
		case "/3/device/gone":
			w.WriteHeader(http.StatusGone)
			_, _ = w.Write([]byte(`{"reason":"Unregistered"}`))
		case "/3/device/bad":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"reason":"BadDeviceToken"}`))
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"reason":"BadCertificate"}`))
		}
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()

	cfg, _ := testAppleConfig(t)
	signer, _ := NewAppleSigner(cfg)
	pusher := signer.NewPusher()
	pusher.baseUrl = server.URL
	pusher.client.Transport.(*http.Transport).TLSClientConfig.RootCAs = server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs

	ctx := context.Background()
	if err := pusher.Push(ctx, "ok"); err != nil {
		t.Fatal(err)
	}
	if gotTopic != "pass.de.test" || gotPath != "/3/device/ok" || gotProto != "HTTP/2.0" {
		t.Fatalf("request: topic %q path %q proto %q", gotTopic, gotPath, gotProto)
	}
	for _, token := range []string{"gone", "bad"} {
		if err := pusher.Push(ctx, token); !errors.Is(err, ErrDeviceGone) {
			t.Fatalf("%s: expected ErrDeviceGone, got %v", token, err)
		}
	}
	if err := pusher.Push(ctx, "other"); err == nil || errors.Is(err, ErrDeviceGone) {
		t.Fatalf("expected a plain error, got %v", err)
	}
}
