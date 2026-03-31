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
 API Layer → Signature Verification → Risk Checks
 │
 ├─► Append to DB Write-Ahead Log (WAL)
 ▼
 Matching Engine (single-threaded)
 ├─ In-memory Order Book
 ├─ In-memory Balances & Nonces
 ├─ Trade Execution
 └─ Emits events via Go Channels
    ├─► WebSocket Broadcaster
    └─► State Updater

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
- Real-time Market Data: Broadcasts L2 order book updates and executed trades via WebSockets.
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
### Sparse Merkle Tree (SMT) Commitments
- Maintains a Sparse Merkle Tree mapping User Addresses to Balance Hashes.
- Allows $O(\\log N)$ state updates without rebuilding the entire tree.
- Store Merkle root in the database.
- Clients can verify their exact balances cryptographically using Merkle proofs.
### Durability & Crash Recovery
- **Write-Ahead Log (WAL):** All cryptographically verified orders are appended to a DB-backed WAL before engine processing.
- **Snapshots:** PostgreSQL periodically stores state snapshots (balances, nonces, and the `last_processed_sequence_number`).
- **Recovery:** On startup, the engine loads the latest state snapshot from PostgreSQL, then replays the WAL sequentially to perfectly reconstruct the in-memory order book. No limit orders are lost during a crash.
---
## Tech Stack
- Go — backend and single-threaded matching engine
- PostgreSQL — WAL and durable state snapshots
- `go-ethereum/crypto` — secp256k1 ECDSA signing & verification (Ethereum standard)
- `gorilla/websocket` — real-time L2 market data streaming
- Custom Sparse Merkle Tree (SMT) implementation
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
