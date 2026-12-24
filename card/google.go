package card

import (
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

const googleSaveUrl = "https://pay.google.com/gp/v/save/"

type googleServiceAccount struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
}

// GoogleSigner creates "Save to Google Wallet" links for Generic passes.
type GoogleSigner struct {
	cfg   *Config
	email string
	key   *rsa.PrivateKey
}

func NewGoogleSigner(cfg *Config) (*GoogleSigner, error) {
	g := cfg.Google
	if !g.Enabled {
		return nil, errors.New("google wallet is not enabled in the wallet config")
	}
	if g.IssuerId == "" || g.ClassSuffix == "" {
		return nil, errors.New("google wallet config needs issuer_id and class_suffix")
	}

	raw, err := os.ReadFile(g.ServiceAccountFile)
	if err != nil {
		return nil, fmt.Errorf("service account: %w", err)
	}
	var sa googleServiceAccount
	if err := json.Unmarshal(raw, &sa); err != nil {
		return nil, fmt.Errorf("service account: %w", err)
	}
	key, err := jwt.ParseRSAPrivateKeyFromPEM([]byte(sa.PrivateKey))
	if err != nil {
		return nil, fmt.Errorf("service account key: %w", err)
	}

	return &GoogleSigner{cfg: cfg, email: sa.ClientEmail, key: key}, nil
}

type localized struct {
	DefaultValue localizedValue `json:"defaultValue"`
}

type localizedValue struct {
	Language string `json:"language"`
	Value    string `json:"value"`
}

func de(value string) *localized {
	return &localized{DefaultValue: localizedValue{Language: "de", Value: value}}
}

// SaveUrl returns the link that adds the holder's card to Google Wallet. Opening it again for the same card
// shows the existing pass; the object id is derived from the card id.
func (s *GoogleSigner) SaveUrl(h Holder) (string, error) {
	g := s.cfg.Google
	classId := g.IssuerId + "." + g.ClassSuffix
	objectId := g.IssuerId + "." + strings.ReplaceAll(h.CardId, "-", "")

	object := map[string]any{
		"id":        objectId,
		"classId":   classId,
		"state":     "ACTIVE",
		"cardTitle": de(s.cfg.OrganizationName),
		"subheader": de("Mitglied"),
		"header":    de(h.FullName()),
		"barcode": map[string]any{
			"type":          "QR_CODE",
			"value":         h.CardId,
			"alternateText": h.CardId,
		},
	}
	modules := []map[string]any{}
	for _, d := range h.Details {
		modules = append(modules, map[string]any{"id": "f_" + d.Key, "header": d.Label, "body": d.Value})
	}
	modules = append(modules, map[string]any{"id": "card_id", "header": "Ausweisnummer", "body": h.CardId})
	if !h.IssuedAt.IsZero() {
		modules = append(modules, map[string]any{"id": "issued", "header": "Ausgestellt", "body": h.IssuedAt.Format("02.01.2006")})
	}
	if s.cfg.BackgroundColor != "" {
		object["hexBackgroundColor"] = s.cfg.BackgroundColor
	}
	if g.LogoUrl != "" {
		object["logo"] = map[string]any{
			"sourceUri":          map[string]any{"uri": g.LogoUrl},
			"contentDescription": de(s.cfg.OrganizationName),
		}
	}
	if s.cfg.InfoText != "" {
		modules = append(modules, map[string]any{"id": "info", "header": "Hinweis", "body": s.cfg.InfoText})
	}
	object["textModulesData"] = modules

	origins := g.Origins
	if origins == nil {
		origins = []string{}
	}

	claims := jwt.MapClaims{
		"iss":     s.email,
		"aud":     "google",
		"typ":     "savetowallet",
		"iat":     time.Now().Unix(),
		"origins": origins,
		"payload": map[string]any{
			// the class is created on the first save if it does not exist yet
			"genericClasses": []map[string]any{{"id": classId}},
			"genericObjects": []map[string]any{object},
		},
	}

	token, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(s.key)
	if err != nil {
		return "", err
	}
	return googleSaveUrl + token, nil
}
