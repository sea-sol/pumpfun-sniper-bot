package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/programs/system"
	"github.com/gagliardetto/solana-go/rpc"

	pb "sniperc/sniperc/proto/geyserpb"

	"github.com/joho/godotenv"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
)

func main() {
	log.Println("🚀 Starting sniper bot monitoring...")
	err := godotenv.Load()
	if err != nil {
		log.Fatal("Error loading .env file")
	}

	buyer := os.Getenv("BUYER_PRIVATE_KEY_PATH")
	if buyer == "" {
		log.Fatal("💉BUYER_PRIVATE_KEY_PATH environment variable not set")
	}

	grpcEndpoint := os.Getenv("GRPC_ENDPOINT")
	if grpcEndpoint == "" {
		log.Fatal("💉GRPC_ENDPOINT environment variable not set")
	}

	grpcAuthToken := os.Getenv("GRPC_AUTH_TOKEN")
	if grpcAuthToken == "" {
		log.Fatal("💉GRPC_AUTH_TOKEN environment variable not set")
	}

	pumpFunPool := solana.MustPublicKeyFromBase58(PUMP_FUN_PROGRAM_ID)
	systemProgramPK := solana.SystemProgramID

	buyerAccount := solana.MustPrivateKeyFromBase58(buyer)
	log.Printf("✔ Buyer's Public Key: %s", buyerAccount.PublicKey().String())

	priceCache := NewPriceCache()
	go priceCache.UpdatePricePeriodically()
	time.Sleep(3 * time.Second)

	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithPerRPCCredentials(tokenAuth{token: grpcAuthToken}),
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(1024*1024*1024),
			grpc.MaxCallSendMsgSize(1024*1024*1024),
		),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:                10 * time.Second,
			Timeout:             5 * time.Second,
			PermitWithoutStream: true,
		}),
	}

	log.Printf("🔌 Connecting to grpc: %s", grpcEndpoint)
	conn, err := grpc.Dial(grpcEndpoint, opts...)
	if err != nil {
		log.Fatalf("💉Failed connection: %v", err)
	}
	defer conn.Close()
	log.Println("✔ gRPC connected.")

	client := pb.NewGeyserClient(conn)
	ctx := context.Background()
	voteFilter := false
	failedFilter := false

	//subscribe to pump_fun program
	subReq := &pb.SubscribeRequest{
		Transactions: map[string]*pb.SubscribeRequestFilterTransactions{
			"pump_fun_subscription": {
				Vote:           voteFilter,
				Failed:         failedFilter,
				AccountInclude: []string{PUMP_FUN_PROGRAM_ID},
			},
		},
		TransactionsStatus: map[string]*pb.SubscribeRequestFilterTransactions{
			"pump_fun_status": {
				Vote:           voteFilter,
				Failed:         failedFilter,
				AccountInclude: []string{PUMP_FUN_PROGRAM_ID},
			},
		},
		Commitment: pb.CommitmentLevel_PROCESSED,
	}

	stream, err := client.Subscribe(ctx)
	if err != nil {
		log.Fatalf("💉Failed to create subscription stream: %v", err)
	}

	if err := stream.Send(subReq); err != nil {
		log.Fatalf("💉Failed to send subscription request: %v", err)
	}
	log.Println("✔ Subscribed. Waiting for 'create' transactions...")
	log.Printf("🎯 Monitoring for tokens with market cap >= $%.2f", MARKET_CAP_THRESHOLD_USD)

	// Use custom Solana RPC endpoint, configurable via env var
	rpcEndpoint := os.Getenv("SOLANA_RPC_ENDPOINT")
	if rpcEndpoint == "" {
		apiKey := os.Getenv("HELIUS_API_KEY")
		if apiKey == "" {
			log.Fatal("Missing HELIUS_API_KEY or SOLANA_RPC_ENDPOINT")
		}
		rpcEndpoint = fmt.Sprintf("https://pomaded-lithotomies-xfbhnqagbt-dedicated.helius-rpc.com/?api-key=%s", apiKey)
	}

	log.Println("Connecting to Solana RPC:", rpcEndpoint)
	rpcClient := rpc.New(rpcEndpoint)

	//Monitor for new mint transactions
	for {
		resp, err := stream.Recv()
		if err == io.EOF {
			log.Println("Geyser stream closed.")
			break
		}
		if err != nil {
			log.Fatalf("💉Error receiving message from stream: %v", err)
		}

		if txUpdate := resp.GetTransaction(); txUpdate != nil {
			tx := txUpdate.GetTransaction()
			message := tx.GetMessage()

			staticAccountKeys := message.GetAccountKeys()
			loadedWritableKeys := tx.Meta.GetLoadedWritableAddresses()
			loadedReadonlyKeys := tx.Meta.GetLoadedReadonlyAddresses()

			fullAccountList := make([][]byte, 0, len(staticAccountKeys)+len(loadedWritableKeys)+len(loadedReadonlyKeys))
			fullAccountList = append(fullAccountList, staticAccountKeys...)
			fullAccountList = append(fullAccountList, loadedWritableKeys...)
			fullAccountList = append(fullAccountList, loadedReadonlyKeys...)

			var pumpFunProgramIndex uint32 = 999
			for i, keyBytes := range fullAccountList {
				if bytes.Equal(keyBytes, pumpFunPool.Bytes()) {
					pumpFunProgramIndex = uint32(i)
					break
				}
			}
			if pumpFunProgramIndex == 999 {
				continue
			}

			for _, instruction := range message.GetInstructions() {
				if instruction.ProgramIdIndex == pumpFunProgramIndex {
					if bytes.HasPrefix(instruction.Data, CREATE_DISCRIMINATOR) {
						instructionAccounts := instruction.GetAccounts()
						if len(instructionAccounts) < 8 {
							continue
						}

						var mintKey, bondingCurveKey, associatedBondingCurveKey solana.PublicKey
						var globalKey, eventAuthorityKey, pumpProgramKey solana.PublicKey
						var creatorKey, creatorVaultKey solana.PublicKey

						knownGlobal := solana.MustPublicKeyFromBase58("4wTV1YmiEkRvAtNtsSGPtUrqRYQMe5SKy2uB4Jjaxnjf")
						knownEventAuth := solana.MustPublicKeyFromBase58("Ce6TQqeHC9p8KetsN6JsjHK7UTZk7nasjjnr7XxXp9F1")
						knownSystemProgram := solana.MustPublicKeyFromBase58("11111111111111111111111111111111")
						knownTokenProgram := solana.MustPublicKeyFromBase58("TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA")
						knownMetadataProgram := solana.MustPublicKeyFromBase58("metaqbxxUerdq28cj1RbAWkYQm3ybzjb6a8bt518x1s")
						knownATAProgram := solana.MustPublicKeyFromBase58("ATokenGPvbdGVxr1b2hvZbsiqW5xWH25efTNsLJA8knL")
						knownComputeBudget := solana.MustPublicKeyFromBase58("ComputeBudget111111111111111111111111111111")
						knownRent := solana.MustPublicKeyFromBase58("SysvarRent111111111111111111111111111111111")

						var unknownAccounts []solana.PublicKey

						for i, accountBytes := range fullAccountList {
							accountPK := solana.PublicKeyFromBytes(accountBytes)

							if accountPK.Equals(knownGlobal) {
								globalKey = accountPK
							} else if accountPK.Equals(knownEventAuth) {
								eventAuthorityKey = accountPK
							} else if accountPK.Equals(knownSystemProgram) {
							} else if accountPK.Equals(knownTokenProgram) {
							} else if accountPK.Equals(pumpFunPool) {
								pumpProgramKey = accountPK
							} else if accountPK.Equals(knownMetadataProgram) {
							} else if accountPK.Equals(knownATAProgram) {
							} else if accountPK.Equals(knownComputeBudget) {
							} else if accountPK.Equals(knownRent) {
							} else {
								unknownAccounts = append(unknownAccounts, accountPK)
							}

							if i == 0 {
								creatorKey = accountPK
							}
						}

						for _, account := range unknownAccounts {
							accountStr := account.String()

							if len(accountStr) >= 4 && accountStr[len(accountStr)-4:] == "pump" {
								mintKey = account
								break
							}
						}

						if !mintKey.IsZero() {
							var remainingAccounts []solana.PublicKey
							for _, account := range unknownAccounts {
								if !account.Equals(mintKey) && !account.Equals(creatorKey) {
									remainingAccounts = append(remainingAccounts, account)
								}
							}

							if len(remainingAccounts) >= 3 {
								bondingCurveKey = remainingAccounts[0]
								associatedBondingCurveKey = remainingAccounts[1]
								if len(fullAccountList) > 7 {
									creatorVaultKey = solana.PublicKeyFromBytes(fullAccountList[7])
								}
							}
						}

						if mintKey.IsZero() && len(instructionAccounts) > 0 {
							mintKey = solana.PublicKeyFromBytes(fullAccountList[instructionAccounts[0]])
						}
						if bondingCurveKey.IsZero() && len(instructionAccounts) > 2 {
							bondingCurveKey = solana.PublicKeyFromBytes(fullAccountList[instructionAccounts[2]])
						}
						if associatedBondingCurveKey.IsZero() && len(instructionAccounts) > 3 {
							associatedBondingCurveKey = solana.PublicKeyFromBytes(fullAccountList[instructionAccounts[3]])
						}

						var initialSolLamports uint64 = 0

						innerInstructions := tx.Meta.GetInnerInstructions()
						for _, inner := range innerInstructions {
							for _, inst := range inner.GetInstructions() {
								progKey := solana.PublicKeyFromBytes(fullAccountList[inst.GetProgramIdIndex()])
								if progKey.Equals(systemProgramPK) {
									if len(inst.GetData()) >= 8 && binary.LittleEndian.Uint32(inst.GetData()[0:4]) == uint32(system.Instruction_Transfer) {
										sourceKey := solana.PublicKeyFromBytes(fullAccountList[inst.GetAccounts()[0]])
										destinationKey := solana.PublicKeyFromBytes(fullAccountList[inst.GetAccounts()[1]])
										lamports := binary.LittleEndian.Uint64(inst.GetData()[4:])
										if destinationKey.Equals(bondingCurveKey) && sourceKey.Equals(creatorKey) {
											if lamports > initialSolLamports {
												initialSolLamports = lamports
											}
										}
									}
								}
							}
						}

						if initialSolLamports > 0 {
							solPriceUSD := priceCache.Get()
							if solPriceUSD > 0 {

								solDepositedInSOL := float64(initialSolLamports) / float64(LamportsPerSOL)

								const INITIAL_VIRTUAL_SOL = 30.0
								const INITIAL_VIRTUAL_TOKENS = 1073000000.0

								k := INITIAL_VIRTUAL_SOL * INITIAL_VIRTUAL_TOKENS
								virtualSolAfter := INITIAL_VIRTUAL_SOL + solDepositedInSOL
								virtualTokensAfter := k / virtualSolAfter

								currentPriceInSol := virtualSolAfter / virtualTokensAfter
								currentPriceUSD := currentPriceInSol * solPriceUSD

								marketCapUSD := currentPriceUSD * TotalSupply

								if marketCapUSD >= MARKET_CAP_THRESHOLD_USD {
									processingMutex.Lock()
									defer processingMutex.Unlock()

									log.Printf("🎯 TARGET ACQUIRED - Market Cap: $%.2f | Mint: %s", marketCapUSD, mintKey.String())
									log.Printf("🚀 Attempting buy transaction...")

									// Find the correct creator_vault PDA for the mint
									var creatorVaultPDA solana.PublicKey
									if !mintKey.IsZero() {
										pda, err := FindCreatorVaultPDA(mintKey, pumpFunPool)
										if err == nil {
											creatorVaultPDA = pda
										}
									}

									// Find the creator_vault account in the fullAccountList
									if !creatorVaultPDA.IsZero() {
										foundVault := FindCreatorVaultInAccountList(creatorVaultPDA, fullAccountList)
										if !foundVault.IsZero() {
											creatorVaultKey = foundVault
										}
									}

									// Prepare trade parameters
									tradeParams := TokenTradeParams{
										MintAddress:                   mintKey,
										BondingCurveAddress:           bondingCurveKey,
										AssociatedBondingCurveAddress: associatedBondingCurveKey,
										CreatorVaultAddress:           creatorVaultKey,
										GlobalAddress:                 globalKey,
										EventAuthorityAddress:         eventAuthorityKey,
										PumpProgramAddress:            pumpProgramKey,
										InitialSolDeposit:             initialSolLamports,
										TraderAccount:                 buyerAccount,
										SolanaClient:                  rpcClient,
									}

									// Execute the token purchase
									err := ExecuteTokenPurchase(tradeParams, BUY_AMOUNT_SOL)
									if err != nil {
										log.Printf("💉Failed to execute token purchase: %v", err)
										continue
									}
								}
							}
						}
					}
				}
			}
		}
	}
}
