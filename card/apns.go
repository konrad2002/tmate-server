package card

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Wallet passes always use the production APNs gateway, also for development builds.
const apnsProductionUrl = "https://api.push.apple.com"

// ErrDeviceGone means the push token is no longer valid; the registration should be removed.
var ErrDeviceGone = errors.New("device is no longer registered for push")

// ApplePusher sends the (empty) "pass changed" push notifications. It authenticates with the pass type
// certificate, which Apple accepts for APNs when the topic is the pass type identifier.
type ApplePusher struct {
	client  *http.Client
	baseUrl string
	topic   string
}

func (s *AppleSigner) NewPusher() *ApplePusher {
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			Certificates: []tls.Certificate{{Certificate: [][]byte{s.cert.Raw}, PrivateKey: s.key, Leaf: s.cert}},
		},
		ForceAttemptHTTP2: true, // APNs only speaks HTTP/2
	}
	return &ApplePusher{
		client:  &http.Client{Transport: transport, Timeout: 15 * time.Second},
		baseUrl: apnsProductionUrl,
		topic:   s.cfg.Apple.PassTypeIdentifier,
	}
}

// Push tells the device behind pushToken that one of its passes changed. The device then asks the web
// service which passes were updated and downloads them.
func (p *ApplePusher) Push(ctx context.Context, pushToken string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseUrl+"/3/device/"+pushToken, bytes.NewReader([]byte("{}")))
	if err != nil {
		return err
	}
	req.Header.Set("apns-topic", p.topic)
	req.Header.Set("Content-Type", "application/json")

	res, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusOK {
		return nil
	}

	body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	var apnsError struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(body, &apnsError)

	if res.StatusCode == http.StatusGone || apnsError.Reason == "BadDeviceToken" || apnsError.Reason == "Unregistered" {
		return ErrDeviceGone
	}
	return fmt.Errorf("apns returned %d %s", res.StatusCode, apnsError.Reason)
}
