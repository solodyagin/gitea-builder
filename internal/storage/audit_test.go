package storage

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestAuditEventCreateWithoutRequestFields(t *testing.T) {
	db, err := Open("sqlite", filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	connection, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if err := db.AutoMigrate(&AuditEvent{}); err != nil {
		t.Fatal(err)
	}
	for _, createdAt := range []time.Time{{}, time.Date(2026, 1, 1, 12, 0, 0, 0, time.FixedZone("test", 3600))} {
		event := AuditEvent{Username: "actor", ActorType: "user", Action: "user.update", ResourceType: "user", Outcome: "success", StatusCode: 200, CreatedAt: createdAt}
		if err := db.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
		var saved AuditEvent
		if err := db.First(&saved, event.ID).Error; err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(saved)
		if err != nil {
			t.Fatal(err)
		}
		var properties map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &properties); err != nil {
			t.Fatal(err)
		}
		if _, present := properties["fields"]; present {
			t.Fatal("removed fields property serialized")
		}
		if saved.Action != event.Action || saved.Username != event.Username || (!createdAt.IsZero() && !saved.CreatedAt.Equal(createdAt)) || event.CreatedAt.Location() != time.UTC {
			t.Fatal("other audit metadata changed")
		}
	}
}
