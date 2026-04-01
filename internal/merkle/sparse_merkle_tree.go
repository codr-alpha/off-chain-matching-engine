package merkle

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

const (
	// treeDepth controls the height of the sparse Merkle tree.
	// A depth of 160 supports one leaf per Ethereum address (160-bit key space).
	treeDepth = 160
)

// zeroHashes[i] is the hash of an empty subtree at depth i.
// zeroHashes[0] is the hash of an empty leaf.
// Precomputed at package init to avoid repeated SHA-256 calls.
var zeroHashes [treeDepth + 1][32]byte

func init() {
	// The empty leaf is the zero byte array.
	zeroHashes[0] = sha256.Sum256([]byte{})
	for i := 1; i <= treeDepth; i++ {
		combined := append(zeroHashes[i-1][:], zeroHashes[i-1][:]...)
		zeroHashes[i] = sha256.Sum256(combined)
	}
}

// SparseMerkleTree is an append/update-optimised SMT that stores only the
// non-empty leaves. The key is a 160-bit Ethereum address; the value is
// arbitrary bytes (typically the hash of a user's balance state).
//
// The tree is not safe for concurrent use.
type SparseMerkleTree struct {
	// leaves maps hex-encoded key to the 32-byte leaf hash.
	leaves map[string][32]byte
	// nodes caches intermediate node hashes keyed by "depth:hexPrefix".
	nodes map[string][32]byte
}

// NewSparseMerkleTree creates an empty SMT.
func NewSparseMerkleTree() *SparseMerkleTree {
	return &SparseMerkleTree{
		leaves: make(map[string][32]byte),
		nodes:  make(map[string][32]byte),
	}
}

// Update inserts or updates a leaf.
// key must be a 20-byte Ethereum address (hex, 0x-prefixed or not).
// value is the pre-image to store; it will be SHA-256 hashed.
func (smt *SparseMerkleTree) Update(key string, value []byte) error {
	bits, err := addressToBits(key)
	if err != nil {
		return fmt.Errorf("invalid key %q: %w", key, err)
	}

	leafHash := sha256.Sum256(value)
	leafKey := bitsToString(bits)
	smt.leaves[leafKey] = leafHash

	// Invalidate all ancestor nodes so they are recomputed on next Root() call.
	// Walking up and deleting is cheaper than recomputing inline.
	prefix := make([]byte, treeDepth)
	copy(prefix, bits)
	for depth := treeDepth; depth >= 0; depth-- {
		nodeKey := fmt.Sprintf("%d:%s", depth, bitsToString(prefix[:depth]))
		delete(smt.nodes, nodeKey)
	}

	return nil
}

// Root returns the current Merkle root as a 64-character hex string.
func (smt *SparseMerkleTree) Root() string {
	hash := smt.computeNode(treeDepth, []byte{})
	return hex.EncodeToString(hash[:])
}

// GenerateProof returns the sibling hashes needed to verify a leaf's inclusion.
// The proof slice has length treeDepth, with index 0 being the sibling at the
// leaf level.
func (smt *SparseMerkleTree) GenerateProof(key string) ([]string, error) {
	bits, err := addressToBits(key)
	if err != nil {
		return nil, fmt.Errorf("invalid key %q: %w", key, err)
	}

	proof := make([]string, treeDepth)
	path := make([]byte, treeDepth)
	copy(path, bits)

	for depth := treeDepth; depth > 0; depth-- {
		siblingPath := make([]byte, depth)
		copy(siblingPath, path[:depth])
		// Flip the last bit to get the sibling.
		siblingPath[depth-1] ^= 1

		sibling := smt.computeNode(depth-1, siblingPath[:depth-1])
		proof[treeDepth-depth] = hex.EncodeToString(sibling[:])
	}

	return proof, nil
}

// VerifyProof checks a Merkle proof against the provided root.
func VerifyProof(key string, value []byte, proof []string, root string) (bool, error) {
	bits, err := addressToBits(key)
	if err != nil {
		return false, fmt.Errorf("invalid key: %w", err)
	}
	if len(proof) != treeDepth {
		return false, fmt.Errorf("proof length must be %d, got %d", treeDepth, len(proof))
	}

	current := sha256.Sum256(value)

	for i := treeDepth - 1; i >= 0; i-- {
		siblingHex := proof[treeDepth-1-i]
		siblingBytes, err := hex.DecodeString(siblingHex)
		if err != nil || len(siblingBytes) != 32 {
			return false, fmt.Errorf("invalid sibling at proof index %d", treeDepth-1-i)
		}
		var sibling [32]byte
		copy(sibling[:], siblingBytes)

		bit := bits[i]
		current = parentHash(bit, current, sibling)
	}

	return hex.EncodeToString(current[:]) == root, nil
}

// ---- private helpers -------------------------------------------------------

// computeNode recursively computes the hash of a subtree.
// depth is the height of the subtree root (0 = leaf level, treeDepth = global root).
// prefix contains the path bits for the left edge of this subtree.
func (smt *SparseMerkleTree) computeNode(depth int, prefix []byte) [32]byte {
	nodeKey := fmt.Sprintf("%d:%s", depth, bitsToString(prefix))

	if cached, ok := smt.nodes[nodeKey]; ok {
		return cached
	}

	if depth == 0 {
		leafKey := bitsToString(prefix)
		if hash, ok := smt.leaves[leafKey]; ok {
			smt.nodes[nodeKey] = hash
			return hash
		}
		return zeroHashes[0]
	}

	leftPrefix := make([]byte, depth)
	copy(leftPrefix, prefix)
	leftPrefix[depth-1] = 0

	rightPrefix := make([]byte, depth)
	copy(rightPrefix, prefix)
	rightPrefix[depth-1] = 1

	left := smt.computeNode(depth-1, leftPrefix[:depth-1])
	right := smt.computeNode(depth-1, rightPrefix[:depth-1])

	combined := append(left[:], right[:]...)
	result := sha256.Sum256(combined)
	smt.nodes[nodeKey] = result
	return result
}

// parentHash returns the hash of a parent node given the current path bit,
// the current node hash, and its sibling.
func parentHash(bit byte, current, sibling [32]byte) [32]byte {
	var combined []byte
	if bit == 0 {
		combined = append(current[:], sibling[:]...)
	} else {
		combined = append(sibling[:], current[:]...)
	}
	return sha256.Sum256(combined)
}

// addressToBits converts an Ethereum address to a 160-bit slice (one byte per bit).
func addressToBits(address string) ([]byte, error) {
	// Strip 0x prefix.
	if len(address) >= 2 && address[:2] == "0x" {
		address = address[2:]
	}
	if len(address) != 40 {
		return nil, fmt.Errorf("expected 40 hex chars, got %d", len(address))
	}
	addrBytes, err := hex.DecodeString(address)
	if err != nil {
		return nil, err
	}

	bits := make([]byte, 160)
	for i, b := range addrBytes {
		for j := 0; j < 8; j++ {
			bits[i*8+j] = (b >> uint(7-j)) & 1
		}
	}
	return bits, nil
}

func bitsToString(bits []byte) string {
	b := make([]byte, len(bits))
	for i, bit := range bits {
		b[i] = '0' + bit
	}
	return string(b)
}
