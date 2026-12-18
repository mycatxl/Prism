package state

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"prism/internal/model"
)

func TestPurchaseRechecksCompletePlanSnapshot(t *testing.T) {
	for _, change := range []string{"unchanged", "unhidden", "reenabled", "duration", "quota"} {
		t.Run(change, func(t *testing.T) {
			repo, existing := purchaseStateFixture(t, false)
			plan, err := repo.GetPlan(existing.PlanID)
			if err != nil {
				t.Fatal(err)
			}
			plan.DurationDays = 30
			if change == "unhidden" || change == "reenabled" {
				plan.IsHidden = true
			}
			if change == "reenabled" {
				plan.Status = "disabled"
			}
			if err := repo.UpsertPlan(*plan); err != nil {
				t.Fatal(err)
			}
			quote, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "unhidden":
				plan.IsHidden = false
			case "reenabled":
				plan.IsHidden = false
				plan.Status = "active"
			case "duration":
				plan.DurationDays++
			case "quota":
				plan.MaxKeys++
			}
			if err := repo.UpsertPlan(*plan); err != nil {
				t.Fatal(err)
			}
			purchase := existing
			purchase.ID = "quoted-subscription"
			purchase.PlanSnapshotJSON = string(quote)
			_, err = repo.PurchasePlanWithBalance(purchase, model.BalanceEntry{
				ID: "quoted-charge", UserID: existing.UserID, DeltaMicro: -1_000_000,
				Reason: model.BalanceReasonPurchase, RefID: existing.PlanID,
				RequestID: "quoted-request", CreatedAtNs: 2,
			}, 2)
			if change == "unchanged" {
				if err != nil {
					t.Fatalf("unchanged purchase quote refused: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrPlanQuoteChanged) || !errors.Is(err, ErrConflict) {
				t.Fatalf("stale purchase quote = %v, want quote conflict", err)
			}
			if balance, err := repo.GetBalance(existing.UserID); err != nil || balance != 2_000_000 {
				t.Fatalf("stale quote changed balance: %d, %v", balance, err)
			}
		})
	}
}

func TestStalePlanUpdateCannotRestoreOldSalesTerms(t *testing.T) {
	for _, field := range []string{"visibility", "status", "price", "quota", "deleted"} {
		t.Run(field, func(t *testing.T) {
			repo, sub := purchaseStateFixture(t, false)
			before, err := repo.GetPlan(sub.PlanID)
			if err != nil {
				t.Fatal(err)
			}
			changed := *before
			switch field {
			case "visibility":
				changed.IsHidden = true
			case "status":
				changed.Status = "disabled"
			case "price":
				changed.PriceMicro++
			case "quota":
				changed.MaxKeys++
			}
			// Deliberately keep the same timestamp: it is not a unique version.
			if field == "deleted" {
				if err := repo.DeletePlan(before.ID); err != nil {
					t.Fatal(err)
				}
			} else if err := repo.UpsertPlan(changed); err != nil {
				t.Fatal(err)
			}
			stale := *before
			stale.Name = "Stale rename"
			want := ErrConflict
			if field == "deleted" {
				want = ErrNotFound
			}
			if err := repo.UpdatePlan(stale, *before); !errors.Is(err, want) {
				t.Fatalf("stale update = %v, want %v", err, want)
			}
			current, err := repo.GetPlan(before.ID)
			if field == "deleted" {
				if !errors.Is(err, ErrNotFound) {
					t.Fatal("a stale edit recreated a deleted plan")
				}
				return
			}
			if err != nil || !reflect.DeepEqual(current, &changed) {
				t.Fatalf("a stale edit changed the current terms: %+v, %v", current, err)
			}
			fresh := changed
			fresh.Name = "Fresh rename"
			if err := repo.UpdatePlan(fresh, changed); err != nil {
				t.Fatalf("an edit against the current version failed: %v", err)
			}
		})
	}
}

func TestPurchaseRechecksPriceBeforeCharging(t *testing.T) {
	for _, price := range []int64{0, 2_000_000} {
		repo, existing := purchaseStateFixture(t, false)
		plan, err := repo.GetPlan(existing.PlanID)
		if err != nil {
			t.Fatal(err)
		}
		plan.PriceMicro = price
		if err := repo.UpsertPlan(*plan); err != nil {
			t.Fatal(err)
		}
		purchase := existing
		purchase.ID = "stale-price-subscription"
		_, err = repo.PurchasePlanWithBalance(purchase, model.BalanceEntry{
			ID: "stale-price-charge", UserID: existing.UserID, DeltaMicro: -1_000_000,
			Reason: model.BalanceReasonPurchase, RefID: existing.PlanID,
			RequestID: "stale-price-request", CreatedAtNs: 2,
		}, 2)
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("purchase at a stale price = %v, want ErrConflict", err)
		}
		if balance, err := repo.GetBalance(existing.UserID); err != nil || balance != 2_000_000 {
			t.Fatalf("stale-price refusal changed balance: %d, %v", balance, err)
		}
		active, err := repo.GetActiveUserSubscription(existing.UserID)
		if err != nil || active.ID != existing.ID {
			t.Fatalf("stale-price refusal changed the subscription: %+v, %v", active, err)
		}
		ledger, err := repo.ListBalanceLedger(existing.UserID, 0)
		if err != nil || len(ledger) != 1 {
			t.Fatalf("stale-price refusal left a ledger entry: %+v, %v", ledger, err)
		}
	}
}

func TestPurchaseRechecksHiddenPlanBeforeCharging(t *testing.T) {
	repo, existing := purchaseStateFixture(t, false)
	plan, err := repo.GetPlan(existing.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	// The service already read the public template; the operator now hides it.
	plan.IsHidden = true
	if err := repo.UpsertPlan(*plan); err != nil {
		t.Fatal(err)
	}
	sub := existing
	sub.ID = "blocked-hidden-purchase"
	_, err = repo.PurchasePlanWithBalance(sub, model.BalanceEntry{
		ID: "blocked-charge", UserID: sub.UserID, DeltaMicro: -1_000_000,
		Reason: model.BalanceReasonPurchase, RefID: sub.PlanID,
		RequestID: "hidden-race", CreatedAtNs: 2,
	}, 2)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("hidden race must refuse a new purchase: %v", err)
	}
	if balance, err := repo.GetBalance(sub.UserID); err != nil || balance != 2_000_000 {
		t.Fatalf("hidden race changed balance: %d, %v", balance, err)
	}
	active, err := repo.GetActiveUserSubscription(sub.UserID)
	if err != nil || active.ID != existing.ID {
		t.Fatalf("hidden race replaced the existing subscription: %+v, %v", active, err)
	}
	ledger, err := repo.ListBalanceLedger(sub.UserID, 0)
	if err != nil || len(ledger) != 1 {
		t.Fatalf("hidden race left a charge: %+v, %v", ledger, err)
	}
	// Visibility does not restrict renewal of an already owned subscription.
	renewal := existing
	renewal.ExpiresAtNs = 3_000
	renewal.PeriodIndex = 1
	if _, err := repo.RenewSubscriptionWithBalance(renewal, existing.PeriodIndex, renewalEntry()); err != nil {
		t.Fatalf("hidden plan renewal refused: %v", err)
	}
}

func TestPlanVisibilityMigrationProtectsPrivateTemplates(t *testing.T) {
	repo, sub := purchaseStateFixture(t, false)
	plan, err := repo.GetPlan(sub.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.IsHidden {
		t.Fatal("existing templates must default to public")
	}
	plan.IsHidden = true
	if err := repo.UpsertPlan(*plan); err != nil {
		t.Fatal(err)
	}
	listed, err := repo.ListPlans()
	if err != nil || len(listed) != 1 || !listed[0].IsHidden {
		t.Fatalf("visibility did not persist: %+v, %v", listed, err)
	}
	down, err := migrationsFS.ReadFile(stateMigrationsPath + "/000033_plan_visibility.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.db.Exec(string(down)); err == nil {
		t.Fatal("downgrade would expose a private template")
	}
	stored, err := repo.GetPlan(plan.ID)
	if err != nil || !stored.IsHidden {
		t.Fatalf("failed downgrade damaged visibility: %+v, %v", stored, err)
	}
	plan.IsHidden = false
	if err := repo.UpsertPlan(*plan); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.db.Exec(string(down)); err != nil {
		t.Fatalf("explicitly public templates must allow downgrade: %v", err)
	}
	up, err := migrationsFS.ReadFile(stateMigrationsPath + "/000033_plan_visibility.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.db.Exec(string(up)); err != nil {
		t.Fatal(err)
	}
	stored, err = repo.GetPlan(plan.ID)
	if err != nil || stored.IsHidden || stored.PriceMicro != plan.PriceMicro {
		t.Fatalf("upgrade changed existing price or visibility: %+v, %v", stored, err)
	}
}

func TestReactivationRechecksPlanStatusBeforeReplacingCurrentSubscription(t *testing.T) {
	repo, paused := purchaseStateFixture(t, false)
	paused.Status = model.SubscriptionStatusSuspended
	if err := repo.UpsertUserSubscription(paused); err != nil {
		t.Fatal(err)
	}
	plan, err := repo.GetPlan(paused.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	plan.IsHidden = true
	plan.Status = "disabled"
	if err := repo.UpsertPlan(*plan); err != nil {
		t.Fatal(err)
	}
	replacementPlan := *plan
	replacementPlan.ID = "replacement-plan"
	replacementPlan.Name = "Replacement active offer"
	replacementPlan.Status = "active"
	if err := repo.UpsertPlan(replacementPlan); err != nil {
		t.Fatal(err)
	}
	snapshot, err := json.Marshal(replacementPlan)
	if err != nil {
		t.Fatal(err)
	}
	current := paused
	current.ID = "replacement-subscription"
	current.PlanID = replacementPlan.ID
	current.PlanSnapshotJSON = string(snapshot)
	current.Status = model.SubscriptionStatusActive
	if err := repo.UpsertUserSubscription(current); err != nil {
		t.Fatal(err)
	}
	resumed := paused
	resumed.Status = model.SubscriptionStatusActive
	if err := repo.ReactivateUserSubscription(resumed, paused); !errors.Is(err, ErrConflict) {
		t.Fatalf("reactivation of a disabled template = %v, want conflict", err)
	}
	live, err := repo.GetActiveUserSubscription(current.UserID)
	if err != nil || live.ID != current.ID {
		t.Fatalf("refused reactivation replaced the current subscription: %+v, %v", live, err)
	}
	stored, err := repo.GetUserSubscription(paused.ID)
	if err != nil || !reflect.DeepEqual(*stored, paused) {
		t.Fatalf("refused reactivation changed paused terms: %+v, %v", stored, err)
	}
}
