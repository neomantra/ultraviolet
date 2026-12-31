//go:build tinygo

package uv

const (
	fnvOffset64 = 14695981039346656037
	fnvPrime64  = 1099511628211
)

// lineHasher replaces hash/maphash on TinyGo, which cannot compile
// internal/runtime/maps under Go 1.27 ("undefined: abi.MapType"; see
// https://github.com/tinygo-org/tinygo/issues/5684). Remove this file and the
// build tag on line_hasher.go once TinyGo supports hash/maphash on Go 1.27+.
//
// Storing the state XORed with fnvOffset64 keeps the zero value ready to hash
// without an explicit Reset and avoids buffering or allocating.
type lineHasher struct {
	sum uint64
}

func (h *lineHasher) Reset() {
	h.sum = 0
}

func (h *lineHasher) WriteString(s string) (int, error) {
	sum := h.sum ^ fnvOffset64
	for i := 0; i < len(s); i++ {
		sum ^= uint64(s[i])
		sum *= fnvPrime64
	}
	h.sum = sum ^ fnvOffset64
	return len(s), nil
}

func (h *lineHasher) Sum64() uint64 {
	return h.sum ^ fnvOffset64
}
