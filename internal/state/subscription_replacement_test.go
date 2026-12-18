package state

import (
	"testing"

	"prism/internal/model"
)

func TestReplaceActiveSubscriptionRollsBackIfReplacementInsertFails(t *testing.T) {
	repo := newTestStateRepo(t)
	mustInsertUser(t, repo, "u-replace", "replacement-user")
	current := model.UserSubscription{
		ID: "s-current", UserID: "u-replace", PlanSnapshotJSON: `{}`, Status: model.SubscriptionStatusActive,
	}
	if err := repo.UpsertUserSubscription(current); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.db.Exec(`CREATE TRIGGER reject_replacement BEFORE INSERT ON user_subscriptions
		BEGIN SELECT RAISE(ABORT, 'injected subscription insert failure'); END`); err != nil {
		t.Fatalf("create insert failure trigger: %v", err)
	}
	replacement := model.UserSubscription{
		ID: "s-replacement", UserID: current.UserID, PlanSnapshotJSON: `{}`, Status: model.SubscriptionStatusActive,
	}
	if err := repo.ReplaceActiveUserSubscription(replacement); err == nil {
		t.Fatal("injected insert should fail")
	}
	rows, err := repo.ListUserSubscriptions()
	if err != nil {
		t.Fatalf("read subscriptions: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != current.ID || rows[0].Status != model.SubscriptionStatusActive {
		t.Fatalf("failed replacement must preserve the old active row: %+v", rows)
	}
}
