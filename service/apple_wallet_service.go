package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/konrad2002/tmate-server/card"
	"github.com/konrad2002/tmate-server/model"
	"github.com/konrad2002/tmate-server/repository"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"strconv"
	"strings"
	"time"
)

// Apple pass update web service (developer.apple.com/documentation/walletpasses).
// Devices that hold a pass register here with the pass's authenticationToken. When the card content
// changes, tMate sends an empty push to the device, which then asks which passes changed and downloads them.

var (
	ErrWalletUnauthorized = errors.New("wallet request not authorized")
	ErrWalletDisabled     = errors.New("apple pass updates are not configured")
)

func newAuthToken() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// ensureAuthToken gives cards issued before the web service existed their token.
func (cs *CardService) ensureAuthToken(c model.MembershipCard) (model.MembershipCard, error) {
	if c.AuthToken != "" {
		return c, nil
	}
	token, err := newAuthToken()
	if err != nil {
		return c, err
	}
	c.AuthToken = token
	return c, cs.cardRepository.UpdateCard(c)
}

// syncContent compares what the pass shows now with the stored hash. On a change it stores the new hash and
// update time and, if push is set, notifies the registered devices. It returns whether the content changed.
func (cs *CardService) syncContent(signer *card.AppleSigner, c *model.MembershipCard, h card.Holder, push bool) (bool, error) {
	hash, err := signer.ContentHash(h)
	if err != nil {
		return false, err
	}
	if hash == c.ContentHash {
		return false, nil
	}

	first := c.ContentHash == ""
	c.ContentHash = hash
	c.UpdatedAt = time.Now()
	if err := cs.cardRepository.UpdateCard(*c); err != nil {
		return false, err
	}
	if push && !first {
		go cs.pushCard(signer, c.CardId)
	}
	return true, nil
}

// pushCard notifies every device that registered the card. Devices whose token Apple rejects are removed.
func (cs *CardService) pushCard(signer *card.AppleSigner, cardId string) int {
	regs, err := cs.registrationRepository.GetByCardId(cardId)
	if err != nil {
		fmt.Println("wallet: failed to load registrations:", err)
		return 0
	}
	if len(regs) == 0 {
		return 0
	}

	pusher := signer.NewPusher()
	sent := 0
	for _, reg := range regs {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := pusher.Push(ctx, reg.PushToken)
		cancel()
		switch {
		case err == nil:
			sent++
		case errors.Is(err, card.ErrDeviceGone):
			fmt.Printf("wallet: removing stale device registration for card %s\n", cardId)
			_ = cs.registrationRepository.DeleteByPushToken(reg.PushToken)
		default:
			fmt.Printf("wallet: push for card %s failed: %v\n", cardId, err)
		}
	}
	return sent
}

func (cs *CardService) webServiceSigner() (*card.Config, *card.AppleSigner, error) {
	cfg, err := card.LoadConfig(walletConfigFile)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Apple.Enabled || cfg.Apple.WebServiceURL == "" {
		return nil, nil, ErrWalletDisabled
	}
	signer, err := card.NewAppleSigner(cfg)
	if err != nil {
		return nil, nil, err
	}
	return cfg, signer, nil
}

// authorize checks the "Authorization: ApplePass <token>" header against the card's token.
func (cs *CardService) authorize(cfg *card.Config, passTypeIdentifier, cardId, authHeader string) (model.MembershipCard, error) {
	if passTypeIdentifier != cfg.Apple.PassTypeIdentifier {
		return model.MembershipCard{}, ErrWalletUnauthorized
	}
	token, ok := strings.CutPrefix(authHeader, "ApplePass ")
	if !ok || token == "" {
		return model.MembershipCard{}, ErrWalletUnauthorized
	}
	c, err := cs.cardRepository.GetCardByCardId(cardId)
	if errors.Is(err, repository.ErrCardNotFound) {
		return model.MembershipCard{}, ErrWalletUnauthorized
	}
	if err != nil {
		return model.MembershipCard{}, err
	}
	if c.AuthToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(c.AuthToken)) != 1 {
		return model.MembershipCard{}, ErrWalletUnauthorized
	}
	return c, nil
}

// RegisterDevice stores the device's push token for the card. created is false if it was already registered.
func (cs *CardService) RegisterDevice(deviceLibraryId, passTypeIdentifier, cardId, authHeader, pushToken string) (bool, error) {
	cfg, _, err := cs.webServiceSigner()
	if err != nil {
		return false, err
	}
	c, err := cs.authorize(cfg, passTypeIdentifier, cardId, authHeader)
	if err != nil {
		return false, err
	}
	if pushToken == "" {
		return false, errors.New("pushToken missing")
	}
	return cs.registrationRepository.Register(model.WalletRegistration{
		DeviceLibraryId:    deviceLibraryId,
		PushToken:          pushToken,
		PassTypeIdentifier: passTypeIdentifier,
		CardId:             c.CardId,
	})
}

func (cs *CardService) UnregisterDevice(deviceLibraryId, passTypeIdentifier, cardId, authHeader string) error {
	cfg, _, err := cs.webServiceSigner()
	if err != nil {
		return err
	}
	if _, err := cs.authorize(cfg, passTypeIdentifier, cardId, authHeader); err != nil {
		return err
	}
	return cs.registrationRepository.Unregister(deviceLibraryId, passTypeIdentifier, cardId)
}

// UpdatedCardIds returns the device's cards that changed after the passesUpdatedSince tag, and the new tag.
// The tag is the latest update time in unix milliseconds.
func (cs *CardService) UpdatedCardIds(deviceLibraryId, passTypeIdentifier, since string) ([]string, string, error) {
	regs, err := cs.registrationRepository.GetByDevice(deviceLibraryId, passTypeIdentifier)
	if err != nil || len(regs) == 0 {
		return nil, "", err
	}
	ids := make([]string, 0, len(regs))
	for _, reg := range regs {
		ids = append(ids, reg.CardId)
	}

	sinceTime := time.Time{}
	if ms, err := strconv.ParseInt(since, 10, 64); err == nil {
		sinceTime = time.UnixMilli(ms)
	}

	cards, err := cs.cardRepository.GetCardsUpdatedSince(ids, sinceTime)
	if err != nil || len(cards) == 0 {
		return nil, "", err
	}
	latest := sinceTime
	serials := make([]string, 0, len(cards))
	for _, c := range cards {
		serials = append(serials, c.CardId)
		if c.UpdatedAt.After(latest) {
			latest = c.UpdatedAt
		}
	}
	return serials, strconv.FormatInt(latest.UnixMilli(), 10), nil
}

// LatestPass builds the current pass for a device and returns when its content last changed.
func (cs *CardService) LatestPass(passTypeIdentifier, cardId, authHeader string) ([]byte, time.Time, error) {
	cfg, signer, err := cs.webServiceSigner()
	if err != nil {
		return nil, time.Time{}, err
	}
	c, err := cs.authorize(cfg, passTypeIdentifier, cardId, authHeader)
	if err != nil {
		return nil, time.Time{}, err
	}
	h, err := cs.holderForCard(cfg, c)
	if err != nil {
		return nil, time.Time{}, err
	}
	// e.g. after a config change: record it and tell the card's other devices too
	if _, err := cs.syncContent(signer, &c, h, true); err != nil {
		return nil, time.Time{}, err
	}
	pass, err := signer.BuildPass(h)
	return pass, c.UpdatedAt, err
}

// MemberChanged updates the member's pass on all registered devices if what it shows has changed.
// Call it after a member was saved; it does nothing if the member has no card or updates are off.
func (cs *CardService) MemberChanged(memberId primitive.ObjectID) {
	cfg, signer, err := cs.webServiceSigner()
	if err != nil {
		if !errors.Is(err, ErrWalletDisabled) {
			fmt.Println("wallet:", err)
		}
		return
	}
	c, err := cs.cardRepository.GetCardByMemberId(memberId)
	if err != nil {
		return
	}
	if _, err := cs.refreshCard(cfg, signer, c); err != nil {
		fmt.Printf("wallet: failed to refresh card of member %s: %v\n", memberId.Hex(), err)
	}
}

func (cs *CardService) refreshCard(cfg *card.Config, signer *card.AppleSigner, c model.MembershipCard) (bool, error) {
	h, err := cs.holderForCard(cfg, c)
	if err != nil {
		return false, err
	}
	return cs.syncContent(signer, &c, h, true)
}

// RefreshResult reports what RefreshAllCards did.
type RefreshResult struct {
	Cards   int `json:"cards"`
	Changed int `json:"changed"`
	Failed  int `json:"failed"`
}

// RefreshAllCards checks every card, e.g. after the wallet config (layout, fields, colours) was changed,
// and pushes the changed ones to their devices.
func (cs *CardService) RefreshAllCards() (RefreshResult, error) {
	cfg, signer, err := cs.webServiceSigner()
	if err != nil {
		return RefreshResult{}, err
	}
	cards, err := cs.cardRepository.GetAllCards()
	if err != nil {
		return RefreshResult{}, err
	}

	result := RefreshResult{Cards: len(cards)}
	for _, c := range cards {
		changed, err := cs.refreshCard(cfg, signer, c)
		if err != nil {
			fmt.Printf("wallet: failed to refresh card %s: %v\n", c.CardId, err)
			result.Failed++
			continue
		}
		if changed {
			result.Changed++
		}
	}
	return result, nil
}
