package main

import "github.com/gagliardetto/solana-go"

var (
	PUMP_FUN_PROGRAM_ID = "6EF8rrecthR5Dkzon8Nwu78hRvfCKubJ14M5uBEwF6P"
	FEE_RECIPIENT       = solana.MustPublicKeyFromBase58("G5UZAVbAf46s7cKWoyKu8kYTip9DGTpbLZ2qa9Aq69dP")
)

const (
	LamportsPerSOL           = 1_000_000_000
	TotalSupply              = 1_000_000_000
	MARKET_CAP_THRESHOLD_USD = 8000.00 // sniper which new tokens above $8000 market cap
	BUY_AMOUNT_SOL           = 0.001
)

var CREATE_DISCRIMINATOR = []byte{0x18, 0x1e, 0xc8, 0x28, 0x05, 0x1c, 0x07, 0x77}
var PUMPFUN_BUY_DISCRIMINATOR = []byte{0x66, 0x06, 0x3d, 0x12, 0x01, 0xda, 0xeb, 0xea}

type tokenAuth struct {
	token string
}
