package modelapi

import (
	"database/sql"
	"errors"
	"sync"
)

// The estimate is an explicit blended price per HTTP attempt, in ten-
// thousandths of a currency unit. Reserve before sending, including retries,
// probes and requests whose final status may never reach the client.
type Spending struct {
	Price, Limit, Spent                                    int64
	Calls, Unpriced, Failed, Pending, UnknownUsage, Tokens int64
}
type ledger interface {
	Get(string, int64, any) error
	Put(string, int64, any) error
}
type Meter struct {
	mu    sync.Mutex
	db    ledger
	state Spending
}

var ErrBudget = errors.New("已达本地请求预算，请在设置中检查估算费用和上限，本次未发送")

func OpenMeter(db ledger) (*Meter, error) {
	m := &Meter{db: db}
	err := db.Get("spending", 1, &m.state)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	// A crash after reserving an attempt leaves an unknown provider charge.
	m.state.UnknownUsage += m.state.Pending
	m.state.Pending = 0
	return m, nil
}
func (m *Meter) Snapshot() Spending { m.mu.Lock(); defer m.mu.Unlock(); return m.state }
func (m *Meter) save(v Spending) error {
	if err := m.db.Put("spending", 1, v); err != nil {
		return err
	}
	m.state = v
	return nil
}
func (m *Meter) Configure(price, limit int64) error {
	if price < 0 || limit < 0 || price > 1e12 || limit > 1e15 || limit > 0 && price == 0 {
		return errors.New("有预算上限时须设置每次请求估价")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.state
	v.Price = price
	v.Limit = limit
	return m.save(v)
}
func (m *Meter) reserve() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.state
	if v.Price < 0 || v.Limit < 0 || v.Spent < 0 || v.Spent > 1e18 || v.Price > 1e12 || v.Limit > 0 && (v.Price == 0 || v.Price > v.Limit-v.Spent) {
		return ErrBudget
	}
	v.Spent += v.Price
	v.Calls++
	v.Pending++
	if v.Price == 0 {
		v.Unpriced++
	}
	return m.save(v)
}
func (m *Meter) finish(usage Usage, failed bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.state
	v.Pending--
	if failed {
		v.Failed++
	}
	if !usage.Known || usage.InputTokens < 0 || usage.OutputTokens < 0 {
		v.UnknownUsage++
	} else {
		v.Tokens += int64(usage.InputTokens) + int64(usage.OutputTokens)
	}
	return m.save(v)
}
