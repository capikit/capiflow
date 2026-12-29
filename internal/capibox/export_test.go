package capibox

// KeepAtMost changes how much of each output is kept, until it is undone.
func KeepAtMost(n int) (undo func()) {
	old := outputMax
	outputMax = n
	return func() { outputMax = old }
}
