# Off‑Chain Matching Engine

A high‑performance off‑chain settlement engine inspired by architectures used by centralized exchanges.
This project is an MVP-level sequencer built as a portfolio demonstration of modern exchange infrastructure, including:
- Fast in‑memory order books
- Deterministic single-threaded matching engine
- Cryptographically signed orders (ECDSA)
- User nonce tracking (replay protection)
- In‑memory balance management with periodic database snapshots
- Periodic Merkle root commitments for state verification
---
## High-Level Architecture

```
Users
 │  (signed orders)
 ▼
 API Layer → Signature Verification → Risk Checks → Engine Channel
 ▼
 Matching Engine (single-threaded)
 ├─ In-memory Order Book
 ├─ In-memory Balances & Nonces
 ├─ Trade Execution (resting order price)
 └─ Emits balance & trade updates

Background Jobs:
 ├─ Periodic DB snapshots (balances, nonces, trades)
 └─ Periodic Merkle tree → store Merkle root

```
### Why this architecture?
- Ultra-low latency matching
- Deterministic execution
- Realistic exchange-like design
- Clear separation of fast path vs durable path
- Demonstrates Web3-relevant cryptography and state commitments
---
## Features (MVP)
### Matching Engine
- Single-threaded deterministic loop
- Order book stored fully in-memory
- Simple price-time priority
- Trades execute at the price of the resting order
### User State
- In-memory balances
- In-memory nonces (replay protection)
- Periodically flushed to PostgreSQL
### Order Security
- Off-chain ECDSA signatures (Ethereum style)
- Server verifies signature before accepting order
- Nonce validation
### Merkle Tree Commitments
- Periodically build a Merkle tree from current balances
- Store Merkle root in the database
- Clients can verify their balances using Merkle proofs
### Durability
- PostgreSQL stores:
  - balance snapshots
  - executed trades
  - last processed nonce per user
  - Merkle roots
### Crash Recovery
At startup:
- Load latest balance + nonce snapshot from DB
- Rebuild empty in-memory order book
- Users can resubmit unfilled orders
---
## Tech Stack
- Go — backend and matching engine
- PostgreSQL — durable state
- ECDSA / secp256k1 — signing & verification
- Custom Merkle tree implementation
- REST API — order submission and state queries
- Docker / Docker Compose — local deployment
---
## Endpoints
---
## Running Locally
---
## Design Decisions
---
## 🎯 Purpose of this Project
This repository is meant to demonstrate:
- deep backend engineering
- exchange-style architecture
- understanding of cryptographic orderflow
- ability to design performant and reliable financial systems
- practical Web3 infrastructure skills
It is intentionally minimal but clean and realistic.
