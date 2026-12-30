package query

import (
	"database/sql"
	"fmt"

	"github.com/dracory/neat/contracts/database/orm"
)

// Transaction runs a callback wrapped in a database transaction.
// The callback function should return errors instead of panicking.
// If the callback returns an error, the transaction is rolled back.
// If the callback completes successfully, the transaction is committed.
func (q *Query) Transaction(txFunc func(tx orm.Query) error, opts ...*sql.TxOptions) error {
	txQuery, err := q.Begin(opts...)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}

	txQ := txQuery.(*Query)

	if err := txFunc(txQ); err != nil {
		if rbErr := txQ.Rollback(); rbErr != nil {
			return fmt.Errorf("transaction error: %v, rollback error: %w", err, rbErr)
		}
		return err
	}

	return txQ.Commit()
}

// doCommit runs beforeCommit hooks, commits, then runs afterCommit hooks.
func (q *Query) doCommit() error {
	for _, cb := range q.beforeCommit {
		if err := cb(); err != nil {
			_ = q.tx.Rollback()
			q.rollbackCacheWrites(q.tx)
			return fmt.Errorf("beforeCommit hook error: %w", err)
		}
	}

	if err := q.tx.Commit(); err != nil {
		q.rollbackCacheWrites(q.tx)
		return err
	}
	q.commitCacheWrites(q.tx)

	for _, cb := range q.afterCommit {
		if err := cb(); err != nil {
			return fmt.Errorf("afterCommit hook error: %w", err)
		}
	}

	return nil
}

// doRollback runs beforeRollback hooks, rolls back, then runs afterRollback hooks.
func (q *Query) doRollback() error {
	for _, cb := range q.beforeRollback {
		_ = cb()
	}

	err := q.tx.Rollback()
	q.rollbackCacheWrites(q.tx)
	for _, cb := range q.afterRollback {
		_ = cb()
	}
	return err
}

// Begin starts a new database transaction.
func (q *Query) Begin(opts ...*sql.TxOptions) (orm.Query, error) {
	var txOpts *sql.TxOptions
	if len(opts) > 0 {
		txOpts = opts[0]
	}

	var tx *sql.Tx
	var err error
	if q.tx != nil {
		// Already in a transaction, create a savepoint for nested transaction
		q.savepointLevel++
		savepointName := fmt.Sprintf("neat_sp_%d", q.savepointLevel)
		// Validate savepoint name is a simple identifier
		if !isSimpleIdentifier(savepointName) {
			return nil, fmt.Errorf("invalid savepoint name")
		}
		var savepointSQL string
		if q.isSQLServer() {
			savepointSQL = fmt.Sprintf("SAVE TRANSACTION %s", savepointName)
		} else {
			savepointSQL = fmt.Sprintf("SAVEPOINT %s", savepointName)
		}
		_, err = q.tx.ExecContext(q.ctx, savepointSQL)
		if err != nil {
			return nil, fmt.Errorf("failed to create savepoint: %w", err)
		}
		// Create a new query instance with the savepoint
		newQuery := q.Clone().(*Query)
		newQuery.savepointName = savepointName
		newQuery.inTransaction = true
		newQuery.tx = q.tx
		return newQuery, nil
	}

	dbConn := q.writeConn()

	tx, err = dbConn.BeginTx(q.ctx, txOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}

	// Create a new query instance with the transaction
	newQuery := q.Clone().(*Query)
	newQuery.tx = tx
	newQuery.inTransaction = true
	newQuery.savepointLevel = 0
	return newQuery, nil
}

// Commit commits the current transaction.
func (q *Query) Commit() error {
	if !q.inTransaction || q.tx == nil {
		return fmt.Errorf("not in a transaction")
	}

	// If this is a nested transaction (savepoint), release it
	if q.savepointName != "" {
		// SQL Server has no RELEASE SAVEPOINT; the savepoint is implicitly committed
		// when the outer transaction commits, so just clear state.
		// Oracle also doesn't support RELEASE SAVEPOINT syntax
		if !q.isSQLServer() && !q.isOracle() {
			_, err := q.tx.ExecContext(q.ctx, fmt.Sprintf("RELEASE SAVEPOINT %s", q.savepointName))
			if err != nil {
				return fmt.Errorf("failed to release savepoint: %w", err)
			}
		}
		q.savepointName = ""
		q.inTransaction = false
		return nil
	}

	err := q.doCommit()
	q.inTransaction = false
	q.tx = nil
	return err
}

// Rollback rolls back the current transaction.
func (q *Query) Rollback() error {
	if !q.inTransaction || q.tx == nil {
		return fmt.Errorf("not in a transaction")
	}

	// If this is a nested transaction (savepoint), rollback to it
	if q.savepointName != "" {
		var rollbackSQL string
		if q.isSQLServer() {
			// SQL Server: ROLLBACK TRANSACTION <name> rolls back to the savepoint
			// and does NOT release it; no separate RELEASE step needed.
			rollbackSQL = fmt.Sprintf("ROLLBACK TRANSACTION %s", q.savepointName)
		} else {
			rollbackSQL = fmt.Sprintf("ROLLBACK TO SAVEPOINT %s", q.savepointName)
		}
		_, err := q.tx.ExecContext(q.ctx, rollbackSQL)
		if err != nil {
			return fmt.Errorf("failed to rollback to savepoint: %w", err)
		}
		// Release the savepoint for non-SQL Server and non-Oracle dialects
		if !q.isSQLServer() && !q.isOracle() {
			_, err = q.tx.ExecContext(q.ctx, fmt.Sprintf("RELEASE SAVEPOINT %s", q.savepointName))
			if err != nil {
				return fmt.Errorf("failed to release savepoint: %w", err)
			}
		}
		q.savepointName = ""
		q.inTransaction = false
		return nil
	}

	err := q.doRollback()
	q.inTransaction = false
	q.tx = nil
	return err
}

// RollbackTo rolls back to a specific savepoint.
func (q *Query) RollbackTo(level string) error {
	if !q.inTransaction || q.tx == nil {
		return fmt.Errorf("not in a transaction")
	}

	// Validate savepoint name is a simple identifier
	if !isSimpleIdentifier(level) {
		return fmt.Errorf("invalid savepoint name")
	}

	// Execute savepoint rollback (dialect-specific)
	var rollbackSQL string
	if q.isSQLServer() {
		rollbackSQL = fmt.Sprintf("ROLLBACK TRANSACTION %s", level)
	} else {
		rollbackSQL = fmt.Sprintf("ROLLBACK TO SAVEPOINT %s", level)
	}
	_, err := q.tx.ExecContext(q.ctx, rollbackSQL)
	if err != nil {
		return fmt.Errorf("failed to rollback to savepoint: %w", err)
	}
	return nil
}

// SavePoint creates a new savepoint within the transaction.
func (q *Query) SavePoint(name string) error {
	if !q.inTransaction || q.tx == nil {
		return fmt.Errorf("not in a transaction")
	}

	// Validate savepoint name is a simple identifier
	if !isSimpleIdentifier(name) {
		return fmt.Errorf("invalid savepoint name")
	}

	// Execute savepoint creation (dialect-specific)
	var savepointSQL string
	if q.isSQLServer() {
		savepointSQL = fmt.Sprintf("SAVE TRANSACTION %s", name)
	} else {
		savepointSQL = fmt.Sprintf("SAVEPOINT %s", name)
	}
	_, err := q.tx.ExecContext(q.ctx, savepointSQL)
	if err != nil {
		return fmt.Errorf("failed to create savepoint: %w", err)
	}
	return nil
}

// BeforeCommit registers a callback to run before the transaction is committed.
func (q *Query) BeforeCommit(callback func() error) {
	q.beforeCommit = append(q.beforeCommit, callback)
}

// AfterCommit registers a callback to run after the transaction is committed.
func (q *Query) AfterCommit(callback func() error) {
	q.afterCommit = append(q.afterCommit, callback)
}

// BeforeRollback registers a callback to run before the transaction is rolled back.
func (q *Query) BeforeRollback(callback func() error) {
	q.beforeRollback = append(q.beforeRollback, callback)
}

// AfterRollback registers a callback to run after the transaction is rolled back.
func (q *Query) AfterRollback(callback func() error) {
	q.afterRollback = append(q.afterRollback, callback)
}
