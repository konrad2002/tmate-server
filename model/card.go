package model

import (
	"go.mongodb.org/mongo-driver/bson/primitive"
	"time"
)

// MembershipCard links a member to the id printed on their digital membership card (Apple / Google Wallet).
// It lives in its own collection because member documents are replaced as a whole on every edit.
type MembershipCard struct {
	Identifier primitive.ObjectID `json:"id,omitempty" bson:"_id,omitempty"`
	MemberId   primitive.ObjectID `json:"member_id" bson:"member_id"`
	CardId     string             `json:"card_id" bson:"card_id"`
	// Secret of the Apple pass update web service, never sent to the tMate client
	AuthToken string `json:"-" bson:"auth_token,omitempty"`
	// Hash of what the Apple pass currently shows; a change means registered devices must update
	ContentHash string    `json:"-" bson:"content_hash,omitempty"`
	CreatedAt   time.Time `json:"created_at" bson:"created_at"`
	// Last time the pass content changed (Last-Modified of the Apple pass)
	UpdatedAt time.Time `json:"updated_at,omitempty" bson:"updated_at,omitempty"`
}

// WalletRegistration records that an Apple device holds a card and wants push notifications for it.
type WalletRegistration struct {
	Identifier         primitive.ObjectID `json:"id,omitempty" bson:"_id,omitempty"`
	DeviceLibraryId    string             `json:"device_library_id" bson:"device_library_id"`
	PushToken          string             `json:"-" bson:"push_token"`
	PassTypeIdentifier string             `json:"pass_type_identifier" bson:"pass_type_identifier"`
	CardId             string             `json:"card_id" bson:"card_id"`
	CreatedAt          time.Time          `json:"created_at" bson:"created_at"`
	ModifiedAt         time.Time          `json:"modified_at" bson:"modified_at"`
}
