package app

import "unicode/utf8"

// textRange slices Unicode coordinates without allocating a rune array for a
// potentially enormous result. Budgeting is finalized against encoded JSON later.
func textRange(text string, start, length int) (fragment string, total, end int) {
	total = utf8.RuneCountInString(text)
	start = min(start, total)
	end = total
	if length > 0 {
		end = start + min(length, total-start)
	}
	lo, hi := len(text), len(text)
	index := 0
	for at := range text {
		if index == start {
			lo = at
		}
		if index == end {
			hi = at
			break
		}
		index++
	}
	return text[lo:hi], total, end
}
func viewLength(o options) int {
	n := o.Length
	if o.Budget > 0 && (n == 0 || n > o.Budget) {
		n = o.Budget
	}
	return n
}
