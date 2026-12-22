package journal

// The server's privacy setting (-hide-amounts) removes quantities, values,
// fees and results from account tools; prices, states and tags stay.

// HideAmounts removes the order's quantities, fees and plan.
func (v *OrderView) HideAmounts() {
	v.Size, v.Filled, v.Fee, v.Plan = "", "", "", nil
	for i := range v.Fills {
		f := &v.Fills[i]
		f.Size, f.Fee, f.PnL = "", "", ""
	}
}

// HideAmounts removes the strategy's results, quantities and values.
func (r *StrategyResult) HideAmounts() {
	r.RealizedUSDT, r.FeesUSDT, r.CoinsGained, r.OtherQuotes = "", "", nil, nil
	r.Open.OpenBuyValue = ""
	for i := range r.Open.Inventory {
		h := &r.Open.Inventory[i]
		h.Quantity, h.Cost = "", ""
	}
	for i := range r.Open.AwaitingBuyBack {
		s := &r.Open.AwaitingBuyBack[i]
		s.SoldQuantity, s.NetProceeds, s.BoughtBack = "", "", ""
	}
	for i := range r.Trips {
		t := &r.Trips[i]
		t.SoldQuantity, t.NetProceeds, t.BoughtQuantity, t.Received, t.Spent, t.CoinsGained, t.Realized = "", "", "", "", "", "", ""
	}
}

func (o *OrderRef) hideAmounts() { o.Size, o.Filled = "", "" }

// HideAmounts removes sizes, filled quantities and fees; a size or fill
// difference stays listed without its values.
func (r *ReconcileReport) HideAmounts() {
	for i := range r.Missing {
		r.Missing[i].Expected.hideAmounts()
		r.Missing[i].Filled = ""
	}
	for i := range r.Unexpected {
		r.Unexpected[i].hideAmounts()
	}
	for i := range r.OpenedByExpected {
		r.OpenedByExpected[i].hideAmounts()
	}
	for i := range r.Differences {
		d := &r.Differences[i]
		d.OKX.hideAmounts()
		for j := range d.Fields {
			if f := &d.Fields[j]; f.Field == "size" || f.Field == "filled" {
				f.Expected, f.OKX = "", ""
			}
		}
	}
	for i := range r.UnjournaledFills {
		f := &r.UnjournaledFills[i]
		f.Size, f.Fee = "", ""
	}
}
