package state

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"prism/internal/model"
)

// Deposit intents: allocation, expiry and crediting.
//
// The allocator is the partial unique index on amount_micro. A candidate is
// inserted directly and a conflict means "taken", so the database decides
// instead of a counter table and no extra lock is needed. Allocation also
// releases expired holds first: a hold whose hold_until_ns has passed but which
// no sweep has visited yet would otherwise keep occupying its amount and shrink
// the pool a little with every abandoned intent.

const depositIntentColumns = `id, user_id, amount_micro, status, tx_id,
	created_at_ns, expires_at_ns, hold_until_ns, paid_at_ns, currency, address, contract, rate, credit_micro, rate_observed_at_ns, rate_valid_until_ns`

// InsertDepositIntent allocates an amount and opens an intent in one
// transaction.
//
// The candidate amounts are supplied by the caller in ascending order, starting
// one micro-unit above what the user asked for. Whole amounts - a zero fractional
// part - are never offered by the caller, because a round number is the most
// likely to collide with an unrelated transfer. Expired holds are released
// before the first insert, so the pool is as wide as it should be.
func (r *StateRepo) InsertDepositIntent(intent model.DepositIntent, candidates []int64, nowNs int64) (model.DepositIntent, error) {
	if len(candidates) == 0 {
		return model.DepositIntent{}, ErrConflict
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	tx, err := r.db.Begin()
	if err != nil {
		return model.DepositIntent{}, fmt.Errorf("begin deposit intent: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := releaseExpiredDepositsTx(tx, nowNs); err != nil {
		return model.DepositIntent{}, err
	}

	for _, amount := range candidates {
		row := intent
		row.AmountMicro, row.Status = amount, model.DepositStatusPending
		if row.Currency == "" {
			row.Currency = "usdt"
		}
		if row.Rate == 0 {
			row.Rate = 1
		}
		row.CreditMicro, err = model.ConvertPaymentMicro(amount, row.Rate)
		if err != nil {
			return model.DepositIntent{}, err
		}
		result, err := tx.Exec(`
			INSERT INTO deposit_intents (`+depositIntentColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT DO NOTHING
		`, row.ID, row.UserID, row.AmountMicro, row.Status, row.TxID,
			row.CreatedAtNs, row.ExpiresAtNs, row.HoldUntilNs, row.PaidAtNs, row.Currency, row.Address, row.Contract, row.Rate, row.CreditMicro, row.RateObservedAtNs, row.RateValidUntilNs)
		if err != nil {
			return model.DepositIntent{}, fmt.Errorf("allocate deposit amount: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return model.DepositIntent{}, fmt.Errorf("read allocation result: %w", err)
		}
		if affected == 0 {
			continue
		}
		if err := tx.Commit(); err != nil {
			return model.DepositIntent{}, fmt.Errorf("commit deposit intent: %w", err)
		}
		return row, nil
	}
	return model.DepositIntent{}, ErrConflict
}

// GetDepositIntent returns one intent by id.
func (r *StateRepo) GetDepositIntent(id string) (model.DepositIntent, error) {
	row := r.db.QueryRow(`SELECT `+depositIntentColumns+` FROM deposit_intents WHERE id = ?`, id)
	intent, err := scanDepositIntent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.DepositIntent{}, ErrNotFound
	}
	if err != nil {
		return model.DepositIntent{}, fmt.Errorf("read deposit intent: %w", err)
	}
	return intent, nil
}

// ListDepositIntents returns a user's intents, newest first.
func (r *StateRepo) ListDepositIntents(userID string, limit int) ([]model.DepositIntent, error) {
	query := `SELECT ` + depositIntentColumns + ` FROM deposit_intents
		WHERE user_id = ? ORDER BY created_at_ns DESC, id DESC`
	args := []any{userID}
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list deposit intents: %w", err)
	}
	defer rows.Close()

	result := []model.DepositIntent{}
	for rows.Next() {
		intent, err := scanDepositIntent(rows)
		if err != nil {
			return nil, fmt.Errorf("scan deposit intent: %w", err)
		}
		result = append(result, intent)
	}
	return result, rows.Err()
}

// SweepDeposits ages intents through their two windows and returns how many
// amounts came back to the pool.
//
// An intent leaves the payment window at expires_at_ns and keeps holding its
// amount for a further 15 minutes, so a transfer sent at the last second is
// still credited once solidification catches up. Only after hold_until_ns does
// the amount return to the pool.
func (r *StateRepo) SweepDeposits(nowNs int64) (released int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	tx, err := r.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin deposit sweep: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`
		UPDATE deposit_intents SET status = ?
		WHERE status = ? AND expires_at_ns <= ? AND hold_until_ns > ?
	`, model.DepositStatusUnpaid, model.DepositStatusPending, nowNs, nowNs); err != nil {
		return 0, fmt.Errorf("mark deposits unpaid: %w", err)
	}
	result, err := tx.Exec(`
		UPDATE deposit_intents SET status = ?
		WHERE status IN (?, ?) AND hold_until_ns <= ?
	`, model.DepositStatusReleased, model.DepositStatusPending, model.DepositStatusUnpaid, nowNs)
	if err != nil {
		return 0, fmt.Errorf("release expired deposits: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("read release result: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit deposit sweep: %w", err)
	}
	return int(affected), nil
}

// CreditDeposit applies one on-chain transfer to the intent it belongs to.
//
// The match is by amount and by the transfer's own block time, not by status:
// an intent already marked released still owns transfers whose block time falls
// inside its occupancy, because solidification lags and a payment made at the
// last second is discovered minutes later. Paid intents are excluded - the
// transfer that settled them is already in the ledger.
//
// The ledger write, the status change and the cursor advance share this
// transaction. Advancing the cursor first would lose a transfer for good if the
// process died in between; sharing the transaction means a crash replays both,
// and the (reason, ref_id) unique index makes the replay harmless.
func (r *StateRepo) CreditDeposit(txID string, amountMicro, blockTSNs, nowNs int64, cursorName string, watermarkMs int64, entry model.BalanceEntry, targets ...model.DepositTarget) (model.DepositIntent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	txID = strings.ToLower(strings.TrimSpace(txID))
	if txID == "" {
		return model.DepositIntent{}, fmt.Errorf("%w: deposit transaction id is required", ErrConflict)
	}
	if amountMicro <= 0 {
		return model.DepositIntent{}, fmt.Errorf("%w: deposit amount must be positive", ErrConflict)
	}

	tx, err := r.db.Begin()
	if err != nil {
		return model.DepositIntent{}, fmt.Errorf("begin deposit credit: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// A replayed transfer is answered as a conflict before the match is even
	// attempted: once an intent is paid it no longer matches, so without this
	// check the replay would look like "no intent owns this transfer".
	var settled string
	err = tx.QueryRow(`SELECT id FROM deposit_intents WHERE tx_id = ? AND status = ? LIMIT 1`,
		txID, model.DepositStatusPaid).Scan(&settled)
	if err == nil {
		return model.DepositIntent{}, fmt.Errorf("%w: that deposit was already credited", ErrConflict)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return model.DepositIntent{}, fmt.Errorf("check deposit replay: %w", err)
	}

	target := model.DepositTarget{Currency: "usdt"}
	if len(targets) > 0 {
		target = targets[0]
	}
	intent, err := depositIntentForTransferTx(tx, amountMicro, blockTSNs, target)
	if err != nil {
		return model.DepositIntent{}, err
	}

	current, err := balanceForUpdate(tx, intent.UserID)
	if err != nil {
		return model.DepositIntent{}, err
	}
	entry.UserID = intent.UserID
	entry.DeltaMicro = intent.CreditMicro
	entry.Reason = model.BalanceReasonDeposit
	entry.RefID = txID
	entry.BalanceAfterMicro, err = checkedBalanceAfter(current, intent.CreditMicro)
	if err != nil {
		return model.DepositIntent{}, err
	}
	entry.CreatedAtNs = nowNs
	if _, err := tx.Exec(`
		INSERT INTO user_balance (user_id, balance_micro, updated_at_ns)
		VALUES (?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET
			balance_micro = excluded.balance_micro,
			updated_at_ns = excluded.updated_at_ns
	`, entry.UserID, entry.BalanceAfterMicro, nowNs); err != nil {
		return model.DepositIntent{}, fmt.Errorf("write balance: %w", err)
	}
	if _, err := tx.Exec(`
		INSERT INTO balance_ledger (id, user_id, delta_micro, balance_after_micro,
		                            reason, ref_id, request_id, note, actor, created_at_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, entry.ID, entry.UserID, entry.DeltaMicro, entry.BalanceAfterMicro,
		entry.Reason, entry.RefID, entry.RequestID, entry.Note, entry.Actor,
		entry.CreatedAtNs); err != nil {
		if isSQLiteUniqueConstraint(err) {
			return model.DepositIntent{}, fmt.Errorf("%w: that deposit was already credited", ErrConflict)
		}
		return model.DepositIntent{}, fmt.Errorf("write deposit ledger: %w", err)
	}

	if _, err := tx.Exec(`
		UPDATE deposit_intents SET status = ?, tx_id = ?, paid_at_ns = ?
		WHERE id = ?
	`, model.DepositStatusPaid, txID, nowNs, intent.ID); err != nil {
		return model.DepositIntent{}, fmt.Errorf("settle deposit intent: %w", err)
	}

	if err := advanceChainCursorTx(tx, cursorName, watermarkMs, nowNs); err != nil {
		return model.DepositIntent{}, err
	}

	intent.Status = model.DepositStatusPaid
	intent.TxID = txID
	intent.PaidAtNs = nowNs
	if err := tx.Commit(); err != nil {
		return model.DepositIntent{}, fmt.Errorf("commit deposit credit: %w", err)
	}
	return intent, nil
}

// ChainCursor returns the listener watermark in milliseconds, zero when it has
// never advanced.
func (r *StateRepo) ChainCursor(name string) (int64, error) {
	var watermark int64
	err := r.db.QueryRow(`SELECT watermark_ms FROM chain_cursor WHERE name = ?`, name).Scan(&watermark)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read chain cursor: %w", err)
	}
	return watermark, nil
}

// AdvanceChainCursor records the newest block time already handled. The stored
// watermark only ever grows; see chainCursorUpsert.
//
// The listener calls this for transfers that matched no intent. Nothing was
// written for them, so a crash between reading and advancing only means they are
// read again - which costs nothing, because the alternative order could skip a
// transfer that had already been credited.
func (r *StateRepo) AdvanceChainCursor(name string, watermarkMs, nowNs int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, err := r.db.Exec(chainCursorUpsert, name, watermarkMs, nowNs); err != nil {
		return fmt.Errorf("advance chain cursor: %w", err)
	}
	return nil
}

// chainCursorUpsert advances the watermark monotonically. A page that arrives
// out of order must never pull the cursor back: the transfers between the lower
// mark and the higher one would then be read again (harmless) or, once the page
// limit stops covering them, skipped for good.
const chainCursorUpsert = `
	INSERT INTO chain_cursor (name, watermark_ms, updated_at_ns)
	VALUES (?, ?, ?)
	ON CONFLICT(name) DO UPDATE SET
		watermark_ms = max(chain_cursor.watermark_ms, excluded.watermark_ms),
		updated_at_ns = excluded.updated_at_ns
`

// releaseExpiredDepositsTx is the allocation-time half of the release sweep.
func releaseExpiredDepositsTx(tx *sql.Tx, nowNs int64) error {
	if _, err := tx.Exec(`
		UPDATE deposit_intents SET status = ?
		WHERE status IN (?, ?) AND hold_until_ns <= ?
	`, model.DepositStatusReleased, model.DepositStatusPending, model.DepositStatusUnpaid, nowNs); err != nil {
		return fmt.Errorf("release expired deposits: %w", err)
	}
	return nil
}

// depositIntentForTransferTx finds the intent a transfer belongs to.
//
// The window is [created_at_ns, hold_until_ns) measured on the chain's own
// clock. Transfers older than the intent's creation are refused outright: that
// is what lets an amount be reused, because a straggler for an expired intent
// necessarily predates the intent that holds the amount now.
func depositIntentForTransferTx(tx *sql.Tx, amountMicro, blockTSNs int64, target model.DepositTarget) (model.DepositIntent, error) {
	row := tx.QueryRow(`
		SELECT `+depositIntentColumns+` FROM deposit_intents
		WHERE amount_micro = ? AND status <> ?
		  AND created_at_ns <= ? AND hold_until_ns > ?
		  AND currency = ? AND address = ? AND contract = ?
		  AND EXISTS (SELECT 1 FROM users WHERE users.id = deposit_intents.user_id)
		ORDER BY created_at_ns DESC LIMIT 1
	`, amountMicro, model.DepositStatusPaid, blockTSNs, blockTSNs, target.Currency, target.Address, target.Contract)
	intent, err := scanDepositIntent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.DepositIntent{}, ErrNotFound
	}
	if err != nil {
		return model.DepositIntent{}, fmt.Errorf("match deposit intent: %w", err)
	}
	return intent, nil
}

func advanceChainCursorTx(tx *sql.Tx, name string, watermarkMs, nowNs int64) error {
	if _, err := tx.Exec(chainCursorUpsert, name, watermarkMs, nowNs); err != nil {
		return fmt.Errorf("advance chain cursor: %w", err)
	}
	return nil
}

func scanDepositIntent(row interface{ Scan(...any) error }) (model.DepositIntent, error) {
	var intent model.DepositIntent
	err := row.Scan(&intent.ID, &intent.UserID, &intent.AmountMicro, &intent.Status,
		&intent.TxID, &intent.CreatedAtNs, &intent.ExpiresAtNs, &intent.HoldUntilNs,
		&intent.PaidAtNs, &intent.Currency, &intent.Address, &intent.Contract, &intent.Rate, &intent.CreditMicro, &intent.RateObservedAtNs, &intent.RateValidUntilNs)
	return intent, err
}

// BindLegacyDepositTargets pins destinations missing from pre-upgrade orders.
func (r *StateRepo) BindLegacyDepositTargets(address, contract string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.db.Exec(`UPDATE deposit_intents SET address=?, contract=? WHERE address='' AND currency='usdt'`, address, contract)
	return err
}

// DepositScanTargets includes unreconciled released orders: a payment discovered
// after downtime still belongs to its original block-time window. A completed
// scan retires closed windows after the additional indexing allowance.
func (r *StateRepo) DepositScanTargets() ([]model.DepositTarget, error) {
	rows, err := r.db.Query(`SELECT currency,address,contract,min(created_at_ns) FROM deposit_intents
 WHERE status <> 'paid' AND reconciled_at_ns=0 AND address <> '' AND EXISTS(SELECT 1 FROM users WHERE users.id=deposit_intents.user_id)
 GROUP BY currency,address,contract`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.DepositTarget
	for rows.Next() {
		var t model.DepositTarget
		if err := rows.Scan(&t.Currency, &t.Address, &t.Contract, &t.SinceNs); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ChainScan stores pagination separately from the receipt watermark. The query
// bounds remain fixed across restarts and pages, including equal timestamps.
func (r *StateRepo) ChainScan(name string) (since, until int64, fingerprint string, err error) {
	err = r.db.QueryRow(`SELECT since_ms,until_ms,fingerprint FROM chain_scan_state WHERE name=?`, name).Scan(&since, &until, &fingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}
func (r *StateRepo) SaveChainScan(name string, since, until int64, fingerprint string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.db.Exec(`INSERT INTO chain_scan_state(name,since_ms,until_ms,fingerprint) VALUES(?,?,?,?) ON CONFLICT(name) DO UPDATE SET since_ms=excluded.since_ms,until_ms=excluded.until_ms,fingerprint=excluded.fingerprint`, name, since, until, fingerprint)
	return err
}
func (r *StateRepo) CompleteChainScan(name string, target model.DepositTarget, since, until, nowNs int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Reconcile closed windows only after a further 15-minute indexing allowance.
	_, err = tx.Exec(`UPDATE deposit_intents SET reconciled_at_ns=? WHERE currency=? AND address=? AND contract=? AND created_at_ns>=? AND hold_until_ns<=? AND hold_until_ns<=?`, nowNs, target.Currency, target.Address, target.Contract, since*1_000_000, until*1_000_000, min(nowNs-int64(15*60*1_000_000_000), until*1_000_000-int64(16*60*1_000_000_000)))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM chain_scan_state WHERE name=?`, name); err != nil {
		return err
	}
	return tx.Commit()
}
