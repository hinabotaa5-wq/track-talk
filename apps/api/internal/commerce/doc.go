// Package commerce defines the CM-00 US commerce boundary contracts.
// It has no storage or HTTP side effects. Adapters must persist events and state
// atomically, enforce uniqueness of idempotency keys and exclude test orders
// through EligibleFor before sales, referral, capacity or reward aggregation.
package commerce
