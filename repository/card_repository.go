package repository

import (
	"context"
	"errors"
	"fmt"
	"github.com/konrad2002/tmate-server/model"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"time"
)

var ErrCardNotFound = errors.New("no membership card found")

type CardRepository struct {
	mongoDB    *mongo.Database
	collection *mongo.Collection
}

func NewCardRepository(mongoDB *mongo.Database) CardRepository {
	cr := CardRepository{
		mongoDB:    mongoDB,
		collection: mongoDB.Collection("membership_card"),
	}
	cr.ensureIndexes()
	return cr
}

// ensureIndexes makes both the member and the card id unique: one card per member, no id collisions.
func (cr *CardRepository) ensureIndexes() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := cr.collection.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{"member_id", 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{"card_id", 1}}, Options: options.Index().SetUnique(true)},
	})
	if err != nil {
		fmt.Println("failed to create membership_card indexes:", err)
	}
}

func (cr *CardRepository) getCardByBsonDocument(d interface{}) (model.MembershipCard, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var card model.MembershipCard
	err := cr.collection.FindOne(ctx, d).Decode(&card)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return model.MembershipCard{}, ErrCardNotFound
	}
	return card, err
}

func (cr *CardRepository) GetCardByMemberId(memberId primitive.ObjectID) (model.MembershipCard, error) {
	return cr.getCardByBsonDocument(bson.D{{"member_id", memberId}})
}

func (cr *CardRepository) GetCardByCardId(cardId string) (model.MembershipCard, error) {
	return cr.getCardByBsonDocument(bson.D{{"card_id", cardId}})
}

// SaveCard inserts a new card. A violated unique index is returned as is; check it with mongo.IsDuplicateKeyError.
func (cr *CardRepository) SaveCard(card model.MembershipCard) (model.MembershipCard, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	card.CreatedAt = time.Now()

	r, err := cr.collection.InsertOne(ctx, card)
	if err != nil {
		return model.MembershipCard{}, err
	}

	card.Identifier = r.InsertedID.(primitive.ObjectID)
	return card, nil
}
