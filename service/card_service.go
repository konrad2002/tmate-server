package service

import (
	"errors"
	"fmt"
	"github.com/konrad2002/tmate-server/card"
	"github.com/konrad2002/tmate-server/model"
	"github.com/konrad2002/tmate-server/repository"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

var walletConfigFile = configDir + "wallet/wallet.json"

type CardService struct {
	cardRepository repository.CardRepository
	memberService  MemberService
	configService  ConfigService
	historyService HistoryService
}

func NewCardService(cr repository.CardRepository, ms MemberService, cs ConfigService, hs HistoryService) CardService {
	return CardService{
		cardRepository: cr,
		memberService:  ms,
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

func (cs *CardService) holder(memberId primitive.ObjectID, userId primitive.ObjectID) (card.Holder, error) {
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

	return card.Holder{
		CardId:    c.CardId,
		FirstName: stringValue(member.Data[specialFields.FirstName]),
		LastName:  stringValue(member.Data[specialFields.LastName]),
	}, nil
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

	h, err := cs.holder(memberId, userId)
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

	h, err := cs.holder(memberId, userId)
	if err != nil {
		return "", err
	}

	return signer.SaveUrl(h)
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
