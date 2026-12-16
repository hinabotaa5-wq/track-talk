package commerce

// A06: persistence snapshot for ReferralProgram. The adapter stores counts,
// pairs and coupons as rows and rebuilds the program through
// RestoreReferralProgram so pairing/activation judgments stay in this
// package instead of being reimplemented in the adapter.

// ReferralProgramSnapshot is the full pairing state of one referrer.
type ReferralProgramSnapshot struct {
	ReferrerID string
	Terms      CouponTerms
	Unpaired   []ReferralCount
	Pairs      []*Pair
	// SeenCountIDs / SeenOrderIDs are every count/order already accepted,
	// including dissolved and aged-out ones, so replays stay idempotent.
	SeenCountIDs []string
	SeenOrderIDs []string
	NextSeq      int
}

// Snapshot returns a copy of the program state for persistence.
func (p *ReferralProgram) Snapshot() ReferralProgramSnapshot {
	snap := ReferralProgramSnapshot{
		ReferrerID: p.ReferrerID,
		Terms:      p.Terms,
		Unpaired:   append([]ReferralCount(nil), p.unpaired...),
		NextSeq:    p.nextSeq,
	}
	for _, pair := range p.pairs {
		cp := *pair
		cp.Coupons = append([]Coupon(nil), pair.Coupons...)
		snap.Pairs = append(snap.Pairs, &cp)
	}
	for id := range p.seen {
		if len(id) > 6 && id[:6] == "order:" {
			snap.SeenOrderIDs = append(snap.SeenOrderIDs, id[6:])
		} else {
			snap.SeenCountIDs = append(snap.SeenCountIDs, id)
		}
	}
	return snap
}

// RestoreReferralProgram rebuilds a program from persisted rows. Pairs are
// taken as stored (including dissolved pairs, whose coupons are canceled);
// the adapter derives Pair.Dissolved from the stored pair state.
func RestoreReferralProgram(snap ReferralProgramSnapshot) *ReferralProgram {
	p := NewReferralProgram(snap.ReferrerID, snap.Terms)
	p.unpaired = append([]ReferralCount(nil), snap.Unpaired...)
	for _, pair := range snap.Pairs {
		if pair == nil {
			continue
		}
		cp := *pair
		cp.Coupons = append([]Coupon(nil), pair.Coupons...)
		p.pairs = append(p.pairs, &cp)
		if cp.Seq >= p.nextSeq {
			p.nextSeq = cp.Seq + 1
		}
	}
	for _, id := range snap.SeenCountIDs {
		p.seen[id] = true
	}
	for _, id := range snap.SeenOrderIDs {
		p.seen["order:"+id] = true
	}
	if snap.NextSeq > p.nextSeq {
		p.nextSeq = snap.NextSeq
	}
	return p
}
