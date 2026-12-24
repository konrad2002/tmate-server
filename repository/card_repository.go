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

// UpdateCard replaces the stored card (token, content hash, update time).
func (cr *CardRepository) UpdateCard(card model.MembershipCard) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := cr.collection.ReplaceOne(ctx, bson.D{{"_id", card.Identifier}}, card)
	return err
}

func (cr *CardRepository) getCardsByBsonDocument(d interface{}) ([]model.MembershipCard, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cursor, err := cr.collection.Find(ctx, d)
	if err != nil {
		return nil, err
	}
	var cards []model.MembershipCard
	if err := cursor.All(ctx, &cards); err != nil {
		return nil, err
	}
	return cards, nil
}

func (cr *CardRepository) GetAllCards() ([]model.MembershipCard, error) {
	return cr.getCardsByBsonDocument(bson.D{})
}

// GetCardsUpdatedSince returns the cards among cardIds whose content changed after since.
func (cr *CardRepository) GetCardsUpdatedSince(cardIds []string, since time.Time) ([]model.MembershipCard, error) {
	return cr.getCardsByBsonDocument(bson.D{
		{"card_id", bson.D{{"$in", cardIds}}},
		{"updated_at", bson.D{{"$gt", since}}},
	})
}
