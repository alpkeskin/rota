package handlers

import "sync/atomic"

// SigningKey holds the JWT signing key. It is shared by the login handler and
// the auth middleware; replacing it revokes every token issued before.
type SigningKey struct {
	p atomic.Pointer[[]byte]
}

// NewSigningKey returns a key holding secret.
func NewSigningKey(secret string) *SigningKey {
	k := &SigningKey{}
	k.Set(secret)
	return k
}

// Get returns the current key bytes.
func (k *SigningKey) Get() []byte { return *k.p.Load() }

// Set replaces the key.
func (k *SigningKey) Set(secret string) {
	b := []byte(secret)
	k.p.Store(&b)
}
