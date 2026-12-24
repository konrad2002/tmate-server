package card

import (
	"archive/zip"
	"bytes"
	"crypto"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/smallstep/pkcs7"
)

// Holder is the data printed on a card.
type Holder struct {
	CardId    string
	FirstName string
	LastName  string
	IssuedAt  time.Time
	// Token the device uses for the update web service (Authorization: ApplePass <token>). The web service
	// is only put into the pass when this and apple.web_service_url are set.
	AuthToken string
	// Values of the configured member_fields, already formatted, in config order
	Details []Detail
}

// Detail is one configured member field on the card.
type Detail struct {
	Key   string // column name, unique per card
	Label string
	Value string
	Front bool
}

func (h Holder) FullName() string {
	return strings.TrimSpace(h.FirstName + " " + h.LastName)
}

type passField struct {
	Key   string `json:"key"`
	Label string `json:"label,omitempty"`
	Value string `json:"value"`
	// Lock screen notice when the value changes in an update, %@ is the new value
	ChangeMessage string `json:"changeMessage,omitempty"`
}

type passBarcode struct {
	Format          string `json:"format"`
	Message         string `json:"message"`
	MessageEncoding string `json:"messageEncoding"`
	AltText         string `json:"altText,omitempty"`
}

type passStructure struct {
	HeaderFields    []passField `json:"headerFields,omitempty"`
	PrimaryFields   []passField `json:"primaryFields,omitempty"`
	SecondaryFields []passField `json:"secondaryFields,omitempty"`
	AuxiliaryFields []passField `json:"auxiliaryFields,omitempty"`
	BackFields      []passField `json:"backFields,omitempty"`
}

type passJson struct {
	FormatVersion       int           `json:"formatVersion"`
	PassTypeIdentifier  string        `json:"passTypeIdentifier"`
	SerialNumber        string        `json:"serialNumber"`
	TeamIdentifier      string        `json:"teamIdentifier"`
	OrganizationName    string        `json:"organizationName"`
	Description         string        `json:"description"`
	BackgroundColor     string        `json:"backgroundColor,omitempty"`
	ForegroundColor     string        `json:"foregroundColor,omitempty"`
	LabelColor          string        `json:"labelColor,omitempty"`
	LogoText            string        `json:"logoText,omitempty"`
	WebServiceURL       string        `json:"webServiceURL,omitempty"`
	AuthenticationToken string        `json:"authenticationToken,omitempty"`
	Generic             passStructure `json:"generic"`
	Barcodes            []passBarcode `json:"barcodes"`
	Barcode             passBarcode   `json:"barcode"` // iOS < 9
}

// AppleSigner holds the loaded certificates and images. Build it once per request with NewAppleSigner.
type AppleSigner struct {
	cfg    *Config
	cert   *x509.Certificate
	key    crypto.PrivateKey
	wwdr   *x509.Certificate
	images map[string][]byte
}

func NewAppleSigner(cfg *Config) (*AppleSigner, error) {
	a := cfg.Apple
	if !a.Enabled {
		return nil, errors.New("apple wallet is not enabled in the wallet config")
	}
	if a.PassTypeIdentifier == "" || a.TeamIdentifier == "" {
		return nil, errors.New("apple wallet config needs pass_type_identifier and team_identifier")
	}

	cert, err := loadCertificate(a.CertificateFile)
	if err != nil {
		return nil, fmt.Errorf("pass certificate: %w", err)
	}
	wwdr, err := loadCertificate(a.WWDRCertificateFile)
	if err != nil {
		return nil, fmt.Errorf("WWDR certificate: %w", err)
	}
	key, err := loadPrivateKey(a.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("pass key: %w", err)
	}
	if a.ImagesDir == "" {
		return nil, errors.New("apple wallet config needs images_dir (folder with icon.png and logo.png)")
	}
	images, err := loadImages(a.ImagesDir)
	if err != nil {
		return nil, err
	}

	return &AppleSigner{cfg: cfg, cert: cert, key: key, wwdr: wwdr, images: images}, nil
}

// BuildPass returns the bytes of a signed .pkpass file for the holder.
func (s *AppleSigner) BuildPass(h Holder) ([]byte, error) {
	pass, err := s.passJson(h)
	if err != nil {
		return nil, err
	}

	files := map[string][]byte{"pass.json": pass}
	for name, data := range s.images {
		files[name] = data
	}

	// manifest.json: SHA-1 of every file in the bundle
	manifest := make(map[string]string, len(files))
	for name, data := range files {
		sum := sha1.Sum(data)
		manifest[name] = hex.EncodeToString(sum[:])
	}
	manifestJson, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}

	signature, err := s.sign(manifestJson)
	if err != nil {
		return nil, fmt.Errorf("signing pass: %w", err)
	}

	files["manifest.json"] = manifestJson
	files["signature"] = signature

	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ContentHash identifies what the holder's pass shows (pass.json and images). When it changes, devices that
// hold the pass have to fetch a new version.
func (s *AppleSigner) ContentHash(h Holder) (string, error) {
	pass, err := s.passJson(h)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	sum.Write(pass)
	names := make([]string, 0, len(s.images))
	for name := range s.images {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		sum.Write([]byte(name))
		sum.Write(s.images[name])
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func (s *AppleSigner) passJson(h Holder) ([]byte, error) {
	barcode := passBarcode{
		Format:          "PKBarcodeFormatQR",
		Message:         h.CardId,
		MessageEncoding: "iso-8859-1",
		AltText:         h.CardId,
	}

	// "generic" layout: logo + logo text, the name as primary field, then a single row with up to
	// MaxFrontFields member fields (with a square barcode iOS shows secondary and auxiliary fields in one
	// row only), then the QR code with the card id below it. No header field, so the logo text gets the
	// whole width.
	front := passStructure{
		PrimaryFields: []passField{{Key: "name", Label: "Name", Value: h.FullName(), ChangeMessage: "Name geändert: %@"}},
	}
	back := []passField{{Key: "back_name", Label: "Name", Value: h.FullName()}}

	for _, d := range h.Details {
		if d.Front && len(front.SecondaryFields) < MaxFrontFields {
			front.SecondaryFields = append(front.SecondaryFields, passField{
				Key: "f_" + d.Key, Label: d.Label, Value: d.Value, ChangeMessage: d.Label + " geändert: %@",
			})
		}
		back = append(back, passField{Key: "b_" + d.Key, Label: d.Label, Value: d.Value})
	}

	back = append(back, passField{Key: "back_card_id", Label: "Ausweisnummer", Value: h.CardId})
	if !h.IssuedAt.IsZero() {
		back = append(back, passField{Key: "back_issued", Label: "Ausgestellt am", Value: h.IssuedAt.Format("02.01.2006")})
	}
	if s.cfg.InfoText != "" {
		back = append(back, passField{Key: "back_info", Label: "Hinweis", Value: s.cfg.InfoText})
	}
	front.BackFields = back

	p := passJson{
		FormatVersion:      1,
		PassTypeIdentifier: s.cfg.Apple.PassTypeIdentifier,
		SerialNumber:       h.CardId,
		TeamIdentifier:     s.cfg.Apple.TeamIdentifier,
		OrganizationName:   s.cfg.OrganizationName,
		Description:        s.cfg.Description,
		LogoText:           s.cfg.LogoText,
		Generic:            front,
		Barcodes:           []passBarcode{barcode},
		Barcode:            barcode,
	}
	if s.cfg.Apple.WebServiceURL != "" && h.AuthToken != "" {
		p.WebServiceURL = s.cfg.Apple.WebServiceURL
		p.AuthenticationToken = h.AuthToken
	}

	var err error
	for _, c := range []struct {
		hex string
		dst *string
	}{
		{s.cfg.BackgroundColor, &p.BackgroundColor},
		{s.cfg.ForegroundColor, &p.ForegroundColor},
		{s.cfg.LabelColor, &p.LabelColor},
	} {
		if c.hex == "" {
			continue
		}
		if *c.dst, err = hexToRgb(c.hex); err != nil {
			return nil, err
		}
	}

	return json.Marshal(p)
}

func (s *AppleSigner) sign(manifest []byte) ([]byte, error) {
	sd, err := pkcs7.NewSignedData(manifest)
	if err != nil {
		return nil, err
	}
	sd.SetDigestAlgorithm(pkcs7.OIDDigestAlgorithmSHA256)
	if err := sd.AddSignerChain(s.cert, s.key, []*x509.Certificate{s.wwdr}, pkcs7.SignerInfoConfig{}); err != nil {
		return nil, err
	}
	sd.Detach()
	return sd.Finish()
}

// loadCertificate reads a PEM or DER encoded certificate (Apple ships the WWDR certificate as DER .cer).
func loadCertificate(path string) (*x509.Certificate, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if block, _ := pem.Decode(raw); block != nil {
		raw = block.Bytes
	}
	return x509.ParseCertificate(raw)
}

// loadPrivateKey reads an unencrypted PEM private key (PKCS#1 or PKCS#8).
func loadPrivateKey(path string) (crypto.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("no PEM data found")
	}
	if strings.Contains(block.Type, "ENCRYPTED") {
		return nil, errors.New("key is encrypted, export it without a password (see README)")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	return x509.ParsePKCS8PrivateKey(block.Bytes)
}

func loadImages(dir string) (map[string][]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("pass images: %w", err)
	}

	images := map[string][]byte{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".png") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		images[e.Name()] = data
	}
	if _, ok := images["icon.png"]; !ok {
		return nil, fmt.Errorf("pass images: %s/icon.png is required", dir)
	}
	return images, nil
}
