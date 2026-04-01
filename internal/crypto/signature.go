package crypto

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	gethcrypto "github.com/ethereum/go-ethereum/crypto"
)

// OrderSignaturePayload is the canonical struct that is JSON-encoded and hashed
// before signing. Field order in the JSON encoding is deterministic because
// encoding/json marshals struct fields in declaration order.
type OrderSignaturePayload struct {
	ID       string `json:"id"`
	Owner    string `json:"owner"`
	Market   string `json:"market"`
	Side     string `json:"side"`
	Type     string `json:"type"`
	Price    uint64 `json:"price"`
	Quantity uint64 `json:"quantity"`
	Nonce    uint64 `json:"nonce"`
}

// VerifyOrderSignature recovers the signing address from the ECDSA signature
// and returns an error if it does not match the claimed owner.
//
// The signature must be a 65-byte hex string (r || s || v) where v ∈ {0, 1}.
// go-ethereum's SignHash convention (personal_sign prefix) is NOT applied here;
// the raw Keccak-256 hash of the JSON payload is signed directly so that
// off-chain clients can use any secp256k1 library without Ethereum-specific
// helper methods.
func VerifyOrderSignature(payload OrderSignaturePayload, sigHex string) error {
	hash, err := hashPayload(payload)
	if err != nil {
		return fmt.Errorf("failed to hash order payload: %w", err)
	}

	sigBytes, err := decodeSignature(sigHex)
	if err != nil {
		return fmt.Errorf("invalid signature hex: %w", err)
	}

	recoveredPubKey, err := gethcrypto.SigToPub(hash, sigBytes)
	if err != nil {
		return fmt.Errorf("signature recovery failed: %w", err)
	}

	recoveredAddress := strings.ToLower(gethcrypto.PubkeyToAddress(*recoveredPubKey).Hex())
	expectedAddress := strings.ToLower(payload.Owner)

	if recoveredAddress != expectedAddress {
		return fmt.Errorf("signature mismatch: recovered %s, expected %s",
			recoveredAddress, expectedAddress)
	}

	return nil
}

// SignOrderPayload signs the payload with the given private key (hex-encoded)
// and returns the signature as a hex string.
// This is provided for testing and CLI tooling — the engine itself never signs.
func SignOrderPayload(payload OrderSignaturePayload, privateKeyHex string) (string, error) {
	privKey, err := gethcrypto.HexToECDSA(strings.TrimPrefix(privateKeyHex, "0x"))
	if err != nil {
		return "", fmt.Errorf("invalid private key: %w", err)
	}

	hash, err := hashPayload(payload)
	if err != nil {
		return "", fmt.Errorf("failed to hash payload: %w", err)
	}

	sig, err := gethcrypto.Sign(hash, privKey)
	if err != nil {
		return "", fmt.Errorf("signing failed: %w", err)
	}

	return "0x" + hex.EncodeToString(sig), nil
}

// AddressFromPrivateKey derives the Ethereum address from a hex private key.
// Useful for test helpers.
func AddressFromPrivateKey(privateKeyHex string) (string, error) {
	privKey, err := gethcrypto.HexToECDSA(strings.TrimPrefix(privateKeyHex, "0x"))
	if err != nil {
		return "", fmt.Errorf("invalid private key: %w", err)
	}
	address := gethcrypto.PubkeyToAddress(privKey.PublicKey)
	return strings.ToLower(address.Hex()), nil
}

// ---- private helpers -------------------------------------------------------

// hashPayload JSON-encodes the payload and returns its Keccak-256 hash.
func hashPayload(payload OrderSignaturePayload) ([]byte, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	hash := gethcrypto.Keccak256(data)
	return hash, nil
}

// decodeSignature decodes a 0x-prefixed 65-byte hex signature.
func decodeSignature(sigHex string) ([]byte, error) {
	cleaned := strings.TrimPrefix(sigHex, "0x")
	sigBytes, err := hex.DecodeString(cleaned)
	if err != nil {
		return nil, err
	}
	if len(sigBytes) != 65 {
		return nil, fmt.Errorf("expected 65 bytes, got %d", len(sigBytes))
	}
	// go-ethereum expects v ∈ {0, 1}; some signers produce v ∈ {27, 28}.
	if sigBytes[64] >= 27 {
		sigBytes[64] -= 27
	}
	return sigBytes, nil
}
