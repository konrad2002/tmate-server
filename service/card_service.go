package service

import (
	"errors"
	"fmt"
	"github.com/konrad2002/tmate-server/card"
	"github.com/konrad2002/tmate-server/misc"
	"github.com/konrad2002/tmate-server/model"
	"github.com/konrad2002/tmate-server/repository"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"strconv"
	"strings"
	"time"
)

var walletConfigFile = configDir + "wallet/wallet.json"

type CardService struct {
	cardRepository repository.CardRepository
	memberService  MemberService
	fieldService   FieldService
	configService  ConfigService
	historyService HistoryService
}

func NewCardService(cr repository.CardRepository, ms MemberService, fs FieldService, cs ConfigService, hs HistoryService) CardService {
	return CardService{
		cardRepository: cr,
		memberService:  ms,
		fieldService:   fs,
		configService:  cs,
		historyService: hs,
	}
}

// CardStatus tells the client whether a member already has a card and which wallets are set up.
type CardStatus struct {
	CardId        string `json:"card_id,omitempty"`
	AppleEnabled  bool   `json:"apple_enabled"`
	GoogleEnabled bool   `json:"google_enabled"`
}

func (cs *CardService) GetStatus(memberId primitive.ObjectID) (CardStatus, error) {
	status := CardStatus{}

	if cfg, err := card.LoadConfig(walletConfigFile); err == nil {
		status.AppleEnabled = cfg.Apple.Enabled
		status.GoogleEnabled = cfg.Google.Enabled
	}

	c, err := cs.cardRepository.GetCardByMemberId(memberId)
	if err == nil {
		status.CardId = c.CardId
	} else if !errors.Is(err, repository.ErrCardNotFound) {
		return CardStatus{}, err
	}
	return status, nil
}

// GetOrCreateCard returns the member's card, issuing a new card id on first use. The id never changes afterwards.
func (cs *CardService) GetOrCreateCard(memberId primitive.ObjectID, userId primitive.ObjectID) (model.MembershipCard, error) {
	existing, err := cs.cardRepository.GetCardByMemberId(memberId)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, repository.ErrCardNotFound) {
		return model.MembershipCard{}, err
	}

	if _, err := cs.memberService.GetById(memberId); err != nil {
		return model.MembershipCard{}, fmt.Errorf("member %s not found", memberId.Hex())
	}

	for attempt := 0; attempt < 5; attempt++ {
		cardId, err := card.NewCardId()
		if err != nil {
			return model.MembershipCard{}, err
		}

		saved, err := cs.cardRepository.SaveCard(model.MembershipCard{MemberId: memberId, CardId: cardId})
		if err == nil {
			cs.historyService.LogMemberAction(userId, model.HistoryActionIssueCard, memberId)
			return saved, nil
		}
		if !mongo.IsDuplicateKeyError(err) {
			return model.MembershipCard{}, err
		}
		// either a parallel request created the member's card, or (very unlikely) the id is taken
		if existing, err := cs.cardRepository.GetCardByMemberId(memberId); err == nil {
			return existing, nil
		}
	}
	return model.MembershipCard{}, errors.New("failed to generate a unique card id")
}

func (cs *CardService) holder(cfg *card.Config, memberId primitive.ObjectID, userId primitive.ObjectID) (card.Holder, error) {
	c, err := cs.GetOrCreateCard(memberId, userId)
	if err != nil {
		return card.Holder{}, err
	}

	member, err := cs.memberService.GetById(memberId)
	if err != nil {
		return card.Holder{}, err
	}

	specialFields, err := cs.configService.GetSpecialFields()
	if err != nil {
		return card.Holder{}, err
	}

	h := card.Holder{
		CardId:    c.CardId,
		FirstName: stringValue(member.Data[specialFields.FirstName]),
		LastName:  stringValue(member.Data[specialFields.LastName]),
		IssuedAt:  c.CreatedAt.In(time.Local),
	}

	if len(cfg.MemberFields) > 0 {
		fields, err := cs.fieldService.GetAll()
		if err != nil {
			return card.Holder{}, err
		}
		byName := make(map[string]model.Field, len(fields))
		for _, f := range fields {
			byName[f.Name] = f
		}

		for _, mf := range cfg.MemberFields {
			field, ok := byName[mf.Field]
			if !ok {
				return card.Holder{}, fmt.Errorf("wallet config: member field %q does not exist in the member table", mf.Field)
			}
			label := mf.Label
			if label == "" {
				label = field.DisplayName
			}
			if label == "" {
				label = field.Name
			}
			h.Details = append(h.Details, card.Detail{
				Key:   field.Name,
				Label: label,
				Value: formatFieldValue(field, member.Data[field.Name]),
				Front: mf.OnFront(),
			})
		}
	}
	return h, nil
}

// BuildApplePass returns the signed .pkpass file and the card id.
func (cs *CardService) BuildApplePass(memberId primitive.ObjectID, userId primitive.ObjectID) ([]byte, string, error) {
	cfg, err := card.LoadConfig(walletConfigFile)
	if err != nil {
		return nil, "", err
	}
	signer, err := card.NewAppleSigner(cfg)
	if err != nil {
		return nil, "", err
	}

	h, err := cs.holder(cfg, memberId, userId)
	if err != nil {
		return nil, "", err
	}

	pass, err := signer.BuildPass(h)
	return pass, h.CardId, err
}

// BuildGoogleSaveUrl returns the "Save to Google Wallet" link for the member's card.
func (cs *CardService) BuildGoogleSaveUrl(memberId primitive.ObjectID, userId primitive.ObjectID) (string, error) {
	cfg, err := card.LoadConfig(walletConfigFile)
	if err != nil {
		return "", err
	}
	signer, err := card.NewGoogleSigner(cfg)
	if err != nil {
		return "", err
	}

	h, err := cs.holder(cfg, memberId, userId)
	if err != nil {
		return "", err
	}

	return signer.SaveUrl(h)
}

// GoogleLogoFile returns the configured logo that is served publicly for Google Wallet, or "" if none.
func (cs *CardService) GoogleLogoFile() string {
	cfg, err := card.LoadConfig(walletConfigFile)
	if err != nil {
		return ""
	}
	return cfg.Google.LogoFile
}

const emptyValue = "–"

// formatFieldValue renders a member value (as decoded from Mongo) for the card, according to its column type.
func formatFieldValue(field model.Field, v any) string {
	if v == nil {
		return emptyValue
	}

	var s string
	switch field.Type {
	case model.Date:
		s = formatDate(v)
	case model.Select:
		s = optionLabel(field, stringValue(v))
	case model.MultiSelect:
		var labels []string
		switch values := v.(type) {
		case primitive.A:
			for _, key := range values {
				labels = append(labels, optionLabel(field, stringValue(key)))
			}
		case []any:
			for _, key := range values {
				labels = append(labels, optionLabel(field, stringValue(key)))
			}
		default:
			labels = append(labels, stringValue(v))
		}
		s = strings.Join(labels, ", ")
	case model.Boolean:
		if b, ok := v.(bool); ok {
			if b {
				s = "Ja"
			} else {
				s = "Nein"
			}
		}
	case model.Number:
		if n, err := misc.AnyToInt(v); err == nil {
			s = strconv.Itoa(n)
		} else {
			s = stringValue(v)
		}
	default:
		s = stringValue(v)
	}

	if strings.TrimSpace(s) == "" {
		return emptyValue
	}
	return s
}

func optionLabel(field model.Field, key string) string {
	if field.Data != nil {
		if label, ok := field.Data.Options[key]; ok {
			return label
		}
	}
	return key
}

// formatDate formats a date value as dd.mm.yyyy. Date fields are stored as UTC midnight.
func formatDate(v any) string {
	var t time.Time
	switch d := v.(type) {
	case primitive.DateTime:
		t = d.Time().UTC()
	case time.Time:
		t = d.UTC()
	case string:
		parsed, err := misc.ParseDate(d)
		if err != nil {
			return d
		}
		t = parsed
	default:
		return stringValue(v)
	}
	if t.IsZero() {
		return ""
	}
	return t.Format("02.01.2006")
}

func stringValue(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}
