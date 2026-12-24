package card

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config is read from config/wallet/wallet.json (see config/wallet/example.wallet.json).
// Everything club specific (names, colours, images, which member columns are printed) lives here.
type Config struct {
	OrganizationName string `json:"organization_name"`
	Description      string `json:"description"`
	// Colours as #rrggbb
	BackgroundColor string `json:"background_color"`
	ForegroundColor string `json:"foreground_color"`
	LabelColor      string `json:"label_color"`
	// Text next to the logo on the Apple pass. Long texts are cut off by iOS.
	LogoText string `json:"logo_text"`
	// Text on the back of the Apple pass and in the details of the Google pass
	InfoText string `json:"info_text"`
	// Member table columns printed on the card, in this order. Name (special fields first/last name) and
	// card id are always printed.
	MemberFields []MemberFieldConfig `json:"member_fields"`

	Apple  AppleConfig  `json:"apple"`
	Google GoogleConfig `json:"google"`
}

// MaxFrontFields is the number of fields iOS shows in the one field row next to a square QR code.
const MaxFrontFields = 4

type MemberFieldConfig struct {
	// Name of the member table column (model.Field.Name), e.g. "geburtsdatum"
	Field string `json:"field"`
	// Label on the card. Empty: the column's display name.
	Label string `json:"label,omitempty"`
	// Show on the front of the Apple pass (default true). At most MaxFrontFields fields fit there;
	// all fields are always on the back.
	Front *bool `json:"front,omitempty"`
}

func (f MemberFieldConfig) OnFront() bool {
	return f.Front == nil || *f.Front
}

type AppleConfig struct {
	Enabled            bool   `json:"enabled"`
	PassTypeIdentifier string `json:"pass_type_identifier"`
	TeamIdentifier     string `json:"team_identifier"`
	// PEM or DER files, paths relative to the server's working directory
	CertificateFile     string `json:"certificate_file"`
	KeyFile             string `json:"key_file"`
	WWDRCertificateFile string `json:"wwdr_certificate_file"`
	// Directory with icon.png (required), logo.png and their @2x/@3x variants
	ImagesDir string `json:"images_dir"`
	// Public https URL of the pass update web service, e.g. https://tmate.example.org/api/v1/wallet/apple.
	// Empty: passes are not updated automatically.
	WebServiceURL string `json:"web_service_url"`
}

type GoogleConfig struct {
	Enabled            bool   `json:"enabled"`
	IssuerId           string `json:"issuer_id"`
	ClassSuffix        string `json:"class_suffix"`
	ServiceAccountFile string `json:"service_account_file"`
	// Public https URL of the logo (Google fetches it, it cannot be bundled)
	LogoUrl string `json:"logo_url"`
	// Local PNG served publicly at /api/v1/card/logo.png, so logo_url can point to tMate itself
	LogoFile string `json:"logo_file"`
	// Web origins allowed to show the "Save to Google Wallet" button. Not needed for plain links.
	Origins []string `json:"origins"`
}

func LoadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("invalid wallet config %s: %w", path, err)
	}

	front := 0
	for i, f := range cfg.MemberFields {
		if f.Field == "" {
			return nil, fmt.Errorf("wallet config: member_fields[%d] has no field", i)
		}
		if f.OnFront() {
			front++
		}
	}
	if front > MaxFrontFields {
		return nil, errors.New("wallet config: at most 4 member_fields can be on the front, set \"front\": false for the others")
	}
	return &cfg, nil
}

// hexToRgb converts #rrggbb to the rgb(r, g, b) notation that Apple Wallet requires.
func hexToRgb(hex string) (string, error) {
	h := strings.TrimPrefix(hex, "#")
	if len(h) != 6 {
		return "", fmt.Errorf("colour %q is not #rrggbb", hex)
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return "", fmt.Errorf("colour %q is not #rrggbb", hex)
	}
	return fmt.Sprintf("rgb(%d, %d, %d)", v>>16&0xff, v>>8&0xff, v&0xff), nil
}
