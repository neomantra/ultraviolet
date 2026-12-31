//go:build !tinygo

package uv

import "hash/maphash"

type lineHasher = maphash.Hash
