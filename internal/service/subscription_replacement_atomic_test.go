package service

import (
	"path/filepath"
	"testing"
	"time"

	"prism/internal/model"
	"prism/internal/state"
)

func TestAssignSubscriptionKeepsCurrentGrantWhenReplacementInsertFails(t *testing.T) {
	root := t.TempDir()
	engine, closer, err := state.PersistenceBootstrap(filepath.Join(root, "state"), filepath.Join(root, "cache"))
	if err != nil {
		t.Fatalf("PersistenceBootstrap: %v", err)
	}
	t.Cleanup(func() { _ = closer.Close() })
	cp := &ControlPlaneService{Engine: engine}
	nowNs := time.Now().UnixNano()
	plan, err := cp.CreatePlan(PlanInput{Name: "Atomic replacement", DurationDays: 30, Status: "active"}, nowNs)
	if err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	user, err := cp.CreateAccount("atomic-replacement-user", "atomic-replacement-password", model.UserRoleUser, nowNs)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	current, err := cp.AssignSubscription(user.ID, plan.ID, 30, nowNs)
	if err != nil {
		t.Fatalf("initial AssignSubscription: %v", err)
	}

	db, err := state.OpenDB(filepath.Join(root, "state", "state.db"))
	if err != nil {
		t.Fatalf("OpenDB(state.db): %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER reject_subscription_replacement BEFORE INSERT ON user_subscriptions
		BEGIN SELECT RAISE(ABORT, 'injected subscription insert failure'); END`); err != nil {
		t.Fatalf("create insert failure trigger: %v", err)
	}
	if _, err := cp.AssignSubscription(user.ID, plan.ID, 30, nowNs+1); err == nil {
		t.Fatal("replacement assignment should fail at the injected insert")
	}
	active, err := engine.GetActiveUserSubscription(user.ID)
	if err != nil {
		t.Fatalf("read active subscription: %v", err)
	}
	if active == nil || active.ID != current.ID || active.Status != model.SubscriptionStatusActive {
		t.Fatalf("failed replacement did not preserve the existing grant: %+v", active)
	}
}
