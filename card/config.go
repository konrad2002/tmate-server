package card

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config is read from config/wallet/wallet.json (see config/wallet/example.wallet.json).
type Config struct {
	OrganizationName string `json:"organization_name"`
	Description      string `json:"description"`
	// Colours as #rrggbb
	BackgroundColor string `json:"background_color"`
	ForegroundColor string `json:"foreground_color"`
	LabelColor      string `json:"label_color"`
	// Text on the back of the Apple pass and in the details of the Google pass
	InfoText string `json:"info_text"`

	Apple  AppleConfig  `json:"apple"`
	Google GoogleConfig `json:"google"`
}

type AppleConfig struct {
	Enabled            bool   `json:"enabled"`
	PassTypeIdentifier string `json:"pass_type_identifier"`
	TeamIdentifier     string `json:"team_identifier"`
	// PEM files, paths relative to the server's working directory
	CertificateFile     string `json:"certificate_file"`
	KeyFile             string `json:"key_file"`
	WWDRCertificateFile string `json:"wwdr_certificate_file"`
	// Directory with icon.png (required), logo.png and their @2x/@3x variants. Default: assets/wallet/apple
	ImagesDir string `json:"images_dir"`
}

type GoogleConfig struct {
	Enabled            bool   `json:"enabled"`
	IssuerId           string `json:"issuer_id"`
	ClassSuffix        string `json:"class_suffix"`
	ServiceAccountFile string `json:"service_account_file"`
	// Public https URL of the logo (Google fetches it, it cannot be bundled)
	LogoUrl string `json:"logo_url"`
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
