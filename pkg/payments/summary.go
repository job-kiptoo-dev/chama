package payments

import "sort"

// PayerTotal aggregates payments for one payer key.
type PayerTotal struct {
	Name       string
	TotalCents int64
	Count      int
}

// Summary aggregates a list of payments.
type Summary struct {
	TotalCents int64
	Count      int
	ByPayer    []PayerTotal
}

// Summarize totals the payments and groups them by PayerKey. The display
// name of a group is the PayerName of its first payment in list order.
// ByPayer is sorted by total descending, then name ascending, and is never
// nil.
func Summarize(list []Payment) Summary {
	s := Summary{ByPayer: []PayerTotal{}}
	index := make(map[string]int)
	for _, p := range list {
		s.TotalCents += p.AmountCents
		s.Count++
		i, ok := index[p.PayerKey]
		if !ok {
			i = len(s.ByPayer)
			index[p.PayerKey] = i
			s.ByPayer = append(s.ByPayer, PayerTotal{Name: p.PayerName})
		}
		s.ByPayer[i].TotalCents += p.AmountCents
		s.ByPayer[i].Count++
	}
	sort.SliceStable(s.ByPayer, func(a, b int) bool {
		pa, pb := s.ByPayer[a], s.ByPayer[b]
		if pa.TotalCents != pb.TotalCents {
			return pa.TotalCents > pb.TotalCents
		}
		return pa.Name < pb.Name
	})
	return s
}
