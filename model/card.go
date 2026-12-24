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
	CreatedAt  time.Time          `json:"created_at" bson:"created_at"`
}
