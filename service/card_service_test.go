package service

import (
	"github.com/konrad2002/tmate-server/model"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"testing"
	"time"
)

func TestFormatFieldValue(t *testing.T) {
	birth := time.Date(2008, 4, 12, 0, 0, 0, 0, time.UTC) // UTC midnight, as date fields are stored
	group := model.Field{Name: "trainingsgruppe", Type: model.Select,
		Data: &model.FieldData{Options: map[string]string{"kader": "Kader", "talente": "Talente"}}}
	tags := model.Field{Name: "aufgaben", Type: model.MultiSelect,
		Data: &model.FieldData{Options: map[string]string{"tr": "Trainer", "kr": "Kampfrichter"}}}

	cases := map[string]struct {
		field model.Field
		in    any
		want  string
	}{
		"date from mongo":   {model.Field{Type: model.Date}, primitive.NewDateTimeFromTime(birth), "12.04.2008"},
		"date as string":    {model.Field{Type: model.Date}, "2008-04-12", "12.04.2008"},
		"select label":      {group, "kader", "Kader"},
		"select unknown":    {group, "neu", "neu"},
		"multi select":      {tags, primitive.A{"tr", "kr"}, "Trainer, Kampfrichter"},
		"boolean":           {model.Field{Type: model.Boolean}, true, "Ja"},
		"number from mongo": {model.Field{Type: model.Number}, int32(42), "42"},
		"string":            {model.Field{Type: model.String}, "Annaberg", "Annaberg"},
		"missing":           {model.Field{Type: model.String}, nil, emptyValue},
		"empty string":      {model.Field{Type: model.String}, "  ", emptyValue},
	}
	for name, c := range cases {
		if got := formatFieldValue(c.field, c.in); got != c.want {
			t.Errorf("%s: got %q want %q", name, got, c.want)
		}
	}
}
