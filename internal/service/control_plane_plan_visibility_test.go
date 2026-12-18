package service

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"prism/internal/model"
)

func TestPurchaseHonorsDisplayedPriceAndPreservesCommittedReplay(t *testing.T) {
	cp, _, _, nowNs := newTenantTestService(t)
	userID := newPurchaseTestUser(t, cp, nowNs)
	plan := mustPlan(t, cp, pricedPlanInput("Quoted price", 5_000_000), nowNs)
	creditUser(t, cp, userID, 20_000_000, nowNs)
	price := int64(5_000_000)
	request := PurchaseInput{PlanID: plan.ID, RequestID: "quoted-price", ExpectedPriceMicro: &price}
	if _, err := cp.UpdatePlan(plan.ID, json.RawMessage(`{"price_micro":6000000}`), nowNs); err != nil {
		t.Fatal(err)
	}
	_, err := cp.SelfPurchase(userID, request, nowNs)
	var serviceErr *ServiceError
	if !errors.As(err, &serviceErr) || serviceErr.Code != "CONFLICT" {
		t.Fatalf("purchase at a stale displayed price = %v", err)
	}
	if balance, err := cp.Engine.GetBalance(userID); err != nil || balance != 20_000_000 {
		t.Fatalf("stale displayed price changed balance: %d, %v", balance, err)
	}
	price = 6_000_000
	paid, err := cp.SelfPurchase(userID, request, nowNs)
	if err != nil || paid.ChargedMicro != price {
		t.Fatalf("confirmed current price was refused: %+v, %v", paid, err)
	}
	if _, err := cp.UpdatePlan(plan.ID, json.RawMessage(`{"is_hidden":true}`), nowNs); err != nil {
		t.Fatal(err)
	}
	replay, err := cp.SelfPurchase(userID, request, nowNs)
	if err != nil || !replay.Replayed || replay.ChargedMicro != 0 {
		t.Fatalf("displayed price blocked an owned hidden replay: %+v, %v", replay, err)
	}
}

func TestConcurrentPlanEditsPreserveHidingAndEmergencyStop(t *testing.T) {
	cp, keyStore, _, nowNs := newTenantTestService(t)
	userID := newPurchaseTestUser(t, cp, nowNs)
	plan := mustPlan(t, cp, pricedPlanInput("Concurrent private offer", 1_000_000), nowNs)
	if _, err := cp.AssignSubscription(userID, plan.ID, 30, nowNs); err != nil {
		t.Fatal(err)
	}
	key, _, err := cp.CreateAccessKey(userID, AccessKeyInput{Name: "Concurrency client"}, nowNs)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 20; attempt++ {
		if _, err := cp.UpdatePlan(plan.ID, json.RawMessage(`{"status":"active","is_hidden":false,"apply_to_existing":true}`), nowNs); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		failures := make(chan error, 2)
		var writers sync.WaitGroup
		for _, patch := range []string{
			`{"max_keys":3,"apply_to_existing":true}`,
			`{"status":"disabled","is_hidden":true}`,
		} {
			writers.Go(func() {
				<-start
				_, err := cp.UpdatePlan(plan.ID, json.RawMessage(patch), nowNs)
				failures <- err
			})
		}
		close(start)
		writers.Wait()
		close(failures)
		for err := range failures {
			if err != nil {
				t.Fatalf("concurrent operator update: %v", err)
			}
		}
		stored, err := cp.Engine.GetPlan(plan.ID)
		if err != nil || !stored.IsHidden || stored.Status != planStatusDisabled {
			t.Fatalf("concurrent edit undid sales controls: %+v, %v", stored, err)
		}
		if state, ok := keyStore.Get(key.ID); !ok || state.Usable(nowNs) {
			t.Fatal("a delayed plan publication restored a stopped key")
		}
	}
}

func TestPurchaseAndRenewalRejectUnrelatedPaymentRequestIDs(t *testing.T) {
	cp, _, _, nowNs := newTenantTestService(t)
	userID := newPurchaseTestUser(t, cp, nowNs)
	first := mustPlan(t, cp, pricedPlanInput("First replay offer", 1_000_000), nowNs)
	second := mustPlan(t, cp, pricedPlanInput("Second replay offer", 1_000_000), nowNs)
	creditUser(t, cp, userID, 10_000_000, nowNs)
	bought, err := cp.SelfPurchase(userID, PurchaseInput{PlanID: first.ID, RequestID: "purchase-request"}, nowNs)
	if err != nil {
		t.Fatal(err)
	}
	_, err = cp.SelfPurchase(userID, PurchaseInput{PlanID: second.ID, RequestID: "purchase-request"}, nowNs)
	var serviceErr *ServiceError
	if !errors.As(err, &serviceErr) || serviceErr.Code != "CONFLICT" {
		t.Fatalf("a different plan reused an owned purchase ID: %v", err)
	}
	_, err = cp.SelfRenew(userID, RenewInput{SubscriptionID: bought.Subscription.ID, RequestID: "purchase-request"}, nowNs)
	if !errors.As(err, &serviceErr) || serviceErr.Code != "CONFLICT" {
		t.Fatalf("a renewal reused a purchase ID: %v", err)
	}
	other, err := cp.CreateAccount("another-buyer", "synthetic-another-buyer-password", model.UserRoleUser, nowNs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.UpdatePlan(first.ID, json.RawMessage(`{"is_hidden":true}`), nowNs); err != nil {
		t.Fatal(err)
	}
	_, err = cp.SelfPurchase(other.ID, PurchaseInput{PlanID: first.ID, RequestID: "purchase-request"}, nowNs)
	if !errors.As(err, &serviceErr) || serviceErr.Code != "NOT_FOUND" {
		t.Fatalf("another user reused an owned hidden purchase ID: %v", err)
	}
	if balance, err := cp.Engine.GetBalance(userID); err != nil || balance != 9_000_000 {
		t.Fatalf("unrelated retries changed balance: %d, %v", balance, err)
	}
}

func TestHiddenPlanSalesAndRenewalLifecycle(t *testing.T) {
	cp, _, _, nowNs := newTenantTestService(t)
	userID := newPurchaseTestUser(t, cp, nowNs)
	in := pricedPlanInput("Private customer", 5_000_000)
	in.IsHidden = true
	plan := mustPlan(t, cp, in, nowNs)
	creditUser(t, cp, userID, 30_000_000, nowNs)

	if !plan.IsHidden {
		t.Fatal("creation lost the visibility option")
	}
	adminPlans, err := cp.ListPlans()
	if err != nil || len(adminPlans) != 1 || !adminPlans[0].IsHidden {
		t.Fatalf("admin catalogue must retain hidden templates: %+v, %v", adminPlans, err)
	}
	publicPlans, err := cp.SelfPlans()
	if err != nil || len(publicPlans) != 0 {
		t.Fatalf("hidden template leaked into public catalogue: %+v, %v", publicPlans, err)
	}
	_, err = cp.SelfPurchase(userID, PurchaseInput{PlanID: plan.ID, RequestID: "hidden-purchase"}, nowNs)
	var serviceErr *ServiceError
	if !errors.As(err, &serviceErr) || serviceErr.Code != "NOT_FOUND" {
		t.Fatalf("direct purchase must hide existence too: %v", err)
	}
	if balance, err := cp.Engine.GetBalance(userID); err != nil || balance != 30_000_000 {
		t.Fatalf("refused purchase changed balance: %d, %v", balance, err)
	}

	// Omitted visibility fields preserve the choice; invalid types cannot clear it.
	updated, err := cp.UpdatePlan(plan.ID, json.RawMessage(`{"name":"Private renamed"}`), nowNs+1)
	if err != nil || !updated.IsHidden {
		t.Fatalf("unrelated patch changed visibility: %+v, %v", updated, err)
	}
	for _, patch := range []string{`{"is_hidden":"false"}`, `{"is_hidden":null}`, `{"is_hidden":1}`} {
		if _, err := cp.UpdatePlan(plan.ID, json.RawMessage(patch), nowNs+2); err == nil {
			t.Fatalf("invalid visibility accepted: %s", patch)
		}
	}
	if _, err := cp.AssignSubscription(userID, plan.ID, 30, nowNs+3); err != nil {
		t.Fatalf("operator must be able to grant a hidden template: %v", err)
	}
	if _, err := cp.CreateInvite(InviteInput{PlanID: plan.ID, MaxUses: 1}, "operator", nowNs+3); err != nil {
		t.Fatalf("hidden template must remain usable by invites: %v", err)
	}
	if _, _, err := cp.CreateAccessKey(userID, AccessKeyInput{Name: "Private client"}, nowNs+4); err != nil {
		t.Fatalf("hidden template must remain usable by existing subscribers: %v", err)
	}

	updated, err = cp.UpdatePlan(plan.ID, json.RawMessage(`{"is_hidden":false}`), nowNs+5)
	if err != nil || updated.IsHidden {
		t.Fatalf("making the template public failed: %+v, %v", updated, err)
	}
	publicPlans, err = cp.SelfPlans()
	if err != nil || len(publicPlans) != 1 {
		t.Fatalf("public template must become available: %+v, %v", publicPlans, err)
	}
	bought, err := cp.SelfPurchase(userID, PurchaseInput{PlanID: plan.ID, RequestID: "public-purchase"}, nowNs+6)
	if err != nil || bought.ChargedMicro != in.PriceMicro {
		t.Fatalf("public purchase: %+v, %v", bought, err)
	}
	before, err := cp.Engine.GetUserSubscription(bought.Subscription.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.UpdatePlan(plan.ID, json.RawMessage(`{"is_hidden":true}`), nowNs+7); err != nil {
		t.Fatal(err)
	}
	after, err := cp.Engine.GetUserSubscription(before.ID)
	if err != nil || after.Status != model.SubscriptionStatusActive || after.PlanSnapshotJSON != before.PlanSnapshotJSON || after.ExpiresAtNs != before.ExpiresAtNs {
		t.Fatalf("hiding must preserve the existing subscription: %+v, %v", after, err)
	}
	renewed, err := cp.SelfRenew(userID, RenewInput{SubscriptionID: before.ID, RequestID: "private-renewal"}, nowNs+8)
	if err != nil || renewed.ChargedMicro != in.PriceMicro {
		t.Fatalf("manual renewal of hidden template: %+v, %v", renewed, err)
	}
	if _, err := cp.SetAutoRenew(userID, before.ID, true); err != nil {
		t.Fatal(err)
	}
	current, err := cp.Engine.GetUserSubscription(before.ID)
	if err != nil {
		t.Fatal(err)
	}
	swept, err := cp.RenewDueSubscriptions(current.ExpiresAtNs - int64(time.Hour))
	if err != nil || swept.Renewed != 1 || swept.Failed != 0 || swept.ShortOfFunds != 0 {
		t.Fatalf("auto-renewal of hidden template: %+v, %v", swept, err)
	}
}

func TestHidingPlanPreservesOwnedPurchaseReplay(t *testing.T) {
	cp, _, _, nowNs := newTenantTestService(t)
	userID := newPurchaseTestUser(t, cp, nowNs)
	plan := mustPlan(t, cp, pricedPlanInput("Replay offer", 5_000_000), nowNs)
	creditUser(t, cp, userID, 20_000_000, nowNs)
	request := PurchaseInput{PlanID: plan.ID, RequestID: "paid-before-hide"}
	paid, err := cp.SelfPurchase(userID, request, nowNs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.UpdatePlan(plan.ID, json.RawMessage(`{"is_hidden":true}`), nowNs+1); err != nil {
		t.Fatal(err)
	}
	replay, err := cp.SelfPurchase(userID, request, nowNs+2)
	if err != nil || !replay.Replayed || replay.ChargedMicro != 0 || replay.Subscription.ID != paid.Subscription.ID {
		t.Fatalf("hiding must preserve a committed purchase retry: %+v, %v", replay, err)
	}
	otherInput := pricedPlanInput("Another private offer", 6_000_000)
	otherInput.IsHidden = true
	other := mustPlan(t, cp, otherInput, nowNs+3)
	for _, input := range []PurchaseInput{
		{PlanID: plan.ID, RequestID: "new-hidden-purchase"},
		{PlanID: other.ID, RequestID: request.RequestID},
	} {
		_, err := cp.SelfPurchase(userID, input, nowNs+4)
		var serviceErr *ServiceError
		if !errors.As(err, &serviceErr) || serviceErr.Code != "NOT_FOUND" {
			t.Fatalf("unowned hidden purchase should remain private: %v", err)
		}
	}
	if balance, err := cp.Engine.GetBalance(userID); err != nil || balance != 15_000_000 {
		t.Fatalf("hidden retries changed balance: %d, %v", balance, err)
	}
}

func TestPausedHiddenPlanCannotResumeWhileDisabled(t *testing.T) {
	cp, keyStore, _, nowNs := newTenantTestService(t)
	userID := newPurchaseTestUser(t, cp, nowNs)
	in := pricedPlanInput("Paused private offer", 1_000_000)
	in.IsHidden = true
	plan := mustPlan(t, cp, in, nowNs)
	sub, err := cp.AssignSubscription(userID, plan.ID, 30, nowNs)
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := cp.CreateAccessKey(userID, AccessKeyInput{Name: "Paused private client"}, nowNs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.UpdateTenantSubscription(sub.ID, json.RawMessage(`{"status":"suspended"}`), nowNs); err != nil {
		t.Fatal(err)
	}
	if _, err := cp.UpdatePlan(plan.ID, json.RawMessage(`{"status":"disabled"}`), nowNs); err != nil {
		t.Fatal(err)
	}
	_, err = cp.UpdateTenantSubscription(sub.ID, json.RawMessage(`{"status":"active"}`), nowNs)
	var serviceErr *ServiceError
	if !errors.As(err, &serviceErr) || serviceErr.Code != "CONFLICT" {
		if state, ok := keyStore.Get(key.ID); ok && state.Usable(nowNs) {
			t.Fatal("resuming a disabled hidden plan restored proxy access")
		}
		t.Fatalf("resume of a disabled hidden plan = %v, want conflict", err)
	}
	paused, err := cp.Engine.GetUserSubscription(sub.ID)
	if err != nil || paused.Status != model.SubscriptionStatusSuspended {
		t.Fatalf("refused resume changed subscription state: %+v, %v", paused, err)
	}
	if state, ok := keyStore.Get(key.ID); !ok || state.Usable(nowNs) {
		t.Fatal("refused resume restored the paused key")
	}
	// Re-enabling alone keeps the subscription paused. The operator can then
	// explicitly restore it; hiding itself must not block that assignment.
	if _, err := cp.UpdatePlan(plan.ID, json.RawMessage(`{"status":"active"}`), nowNs); err != nil {
		t.Fatal(err)
	}
	if state, ok := keyStore.Get(key.ID); !ok || state.Usable(nowNs) {
		t.Fatal("re-enabling the template automatically restored a paused key")
	}
	if _, err := cp.UpdateTenantSubscription(sub.ID, json.RawMessage(`{"status":"active"}`), nowNs); err != nil {
		t.Fatalf("explicit restoration of an enabled hidden plan failed: %v", err)
	}
	if state, ok := keyStore.Get(key.ID); !ok || !state.Usable(nowNs) {
		t.Fatal("explicit restoration did not republish the private subscription")
	}
}
