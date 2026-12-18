package api

import (
	"net/http"
	"testing"

	"prism/internal/config"
)

func TestHiddenPlanInviteRegistrationHTTP(t *testing.T) {
	env := newTenantE2EEnv(t, config.RegistrationInvite)
	admin := env.session()
	admin.mustLogin(tenantE2EAdminUser, tenantE2EAdminPassword)
	created := admin.do(http.MethodPost, "/api/v1/admin/plans", map[string]any{
		"name": "Private invite plan", "duration_days": 30, "price_micro": 5_000_000, "is_hidden": true,
	})
	tenantAssertStatus(t, created, http.StatusCreated)
	planID := tenantField(t, decodeJSONMap(t, created), "id")
	issued := admin.do(http.MethodPost, "/api/v1/admin/invites", map[string]any{"plan_id": planID, "max_uses": 1})
	tenantAssertStatus(t, issued, http.StatusCreated)
	code := tenantField(t, decodeJSONMap(t, issued), "code")
	tenant := env.session()
	registered := tenant.do(http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "private-invite-user", "password": tenantE2ETenantPass, "invite_code": code,
	})
	tenantAssertStatus(t, registered, http.StatusCreated)
	overview := tenant.do(http.MethodGet, "/api/v1/me/overview", nil)
	tenantAssertStatus(t, overview, http.StatusOK)
	sub, ok := decodeJSONMap(t, overview)["subscription"].(map[string]any)
	if !ok || sub["plan_id"] != planID || sub["status"] != "active" {
		t.Fatal("invite registration failed to grant the hidden plan")
	}
	listed := tenant.do(http.MethodGet, "/api/v1/me/plans", nil)
	tenantAssertStatus(t, listed, http.StatusOK)
	if len(tenantItems(t, listed)) != 0 {
		t.Fatal("invite-granted plan became publicly purchasable")
	}
}

func TestPlanVisibilityHTTPBoundary(t *testing.T) {
	env := newTenantE2EEnv(t, config.RegistrationOff)
	admin := env.session()
	admin.mustLogin(tenantE2EAdminUser, tenantE2EAdminPassword)
	for _, value := range []any{nil, "false", 1} {
		invalid := admin.do(http.MethodPost, "/api/v1/admin/plans", map[string]any{
			"name": "Malformed private offer", "duration_days": 30, "price_micro": 5_000_000, "is_hidden": value,
		})
		tenantAssertStatus(t, invalid, http.StatusBadRequest)
	}
	created := admin.do(http.MethodPost, "/api/v1/admin/plans", map[string]any{
		"name": "Private HTTP plan", "duration_days": 30, "max_keys": 2,
		"price_micro": 5_000_000, "is_hidden": true,
	})
	tenantAssertStatus(t, created, http.StatusCreated)
	plan := decodeJSONMap(t, created)
	planID := tenantField(t, plan, "id")
	if plan["is_hidden"] != true {
		t.Fatalf("creation did not retain hidden option: %v", plan["is_hidden"])
	}
	user := admin.do(http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": tenantE2ETenantUser, "password": tenantE2ETenantPass,
		"role": "user", "plan_id": planID, "duration_days": 30,
	})
	tenantAssertStatus(t, user, http.StatusCreated)
	tenant := env.session()
	tenant.mustLogin(tenantE2ETenantUser, tenantE2ETenantPass)
	listed := tenant.do(http.MethodGet, "/api/v1/me/plans", nil)
	tenantAssertStatus(t, listed, http.StatusOK)
	if len(tenantItems(t, listed)) != 0 {
		t.Fatal("hidden template leaked into the self-service catalogue")
	}
	hidden := tenant.do(http.MethodPost, "/api/v1/me/purchases", map[string]any{
		"plan_id": planID, "request_id": "hidden-direct-purchase",
	})
	unknown := tenant.do(http.MethodPost, "/api/v1/me/purchases", map[string]any{
		"plan_id": "nonexistent-plan", "request_id": "unknown-direct-purchase",
	})
	tenantAssertStatus(t, hidden, http.StatusNotFound)
	tenantAssertStatus(t, unknown, http.StatusNotFound)
	if hidden.Body.String() != unknown.Body.String() {
		t.Fatal("purchase refusal reveals the existence of a hidden template")
	}
	overview := tenant.do(http.MethodGet, "/api/v1/me/overview", nil)
	tenantAssertStatus(t, overview, http.StatusOK)
	subscription, ok := decodeJSONMap(t, overview)["subscription"].(map[string]any)
	if !ok || subscription["plan_id"] != planID || subscription["status"] != "active" {
		t.Fatal("operator-assigned private subscription is unavailable")
	}
	userID := tenantField(t, decodeJSONMap(t, user), "id")
	paused := admin.do(http.MethodPatch, "/api/v1/admin/subscriptions/"+tenantField(t, subscription, "id"), map[string]any{"status": "suspended"})
	tenantAssertStatus(t, paused, http.StatusOK)
	inspected := admin.do(http.MethodGet, "/api/v1/admin/users/"+userID, nil)
	tenantAssertStatus(t, inspected, http.StatusOK)
	pausedSub, ok := decodeJSONMap(t, inspected)["subscription"].(map[string]any)
	if !ok || pausedSub["status"] != "suspended" {
		t.Fatal("pausing a private subscription removed its restoration controls")
	}
	restored := admin.do(http.MethodPatch, "/api/v1/admin/subscriptions/"+tenantField(t, subscription, "id"), map[string]any{"status": "active"})
	tenantAssertStatus(t, restored, http.StatusOK)
	updated := admin.do(http.MethodPatch, "/api/v1/admin/plans/"+planID, map[string]any{"is_hidden": false})
	tenantAssertStatus(t, updated, http.StatusOK)
	listed = tenant.do(http.MethodGet, "/api/v1/me/plans", nil)
	tenantAssertStatus(t, listed, http.StatusOK)
	items := tenantItems(t, listed)
	if len(items) != 1 || items[0]["id"] != planID || items[0]["price_micro"] != float64(5_000_000) {
		t.Fatalf("unhiding must restore the public offer at its saved price: %v", items)
	}
}
