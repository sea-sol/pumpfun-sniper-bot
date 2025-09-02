# Pump.fun Sniper Bot

## Features
- **Token monitoring** of Pump.fun token mints via Geyser gRPC
- **Automatic buy** of new tokens above a market cap threshold
- **Low-latency**: avoids unnecessary RPC calls, uses pre-fetched data
- **Configurable** via environment variables

---

## Environment Variables

```
BUYER_PRIVATE_KEY_PATH=

GRPC_ENDPOINT=

GRPC_AUTH_TOKEN=

HELIUS_API_KEY=

SOLANA_RPC=
```

---

## Setup

1. **Clone the repository**
   ```sh
   cd pumpfun-sniper-bot
   ```

2. **Install dependencies**
   ```sh
   go mod tidy
   ```

3. **Generate gRPC code from proto (if needed)**
   ```sh
   protoc --go_out=. --go-grpc_out=. sniperc/sniperc/proto/geyserpb/geyser.proto
   ```

4. **Build the bot**
   ```sh
   go build -o pumpfun-sniper
   ```
   ```sh
   ./pumpfun-sniper
   ```
---

---
