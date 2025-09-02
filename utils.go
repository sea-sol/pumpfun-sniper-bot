package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"log"

	"sync"

	"github.com/gagliardetto/solana-go"
	computebudget "github.com/gagliardetto/solana-go/programs/compute-budget"
	"github.com/gagliardetto/solana-go/rpc"
)

func (t tokenAuth) GetRequestMetadata(ctx context.Context, in ...string) (map[string]string, error) {
	return map[string]string{"x-token": t.token}, nil
}

func (tokenAuth) RequireTransportSecurity() bool {
	return false
}

var processingMutex sync.Mutex

// TokenTradeParams holds all the parameters needed for a token trade
type TokenTradeParams struct {
	MintAddress                   solana.PublicKey
	BondingCurveAddress           solana.PublicKey
	AssociatedBondingCurveAddress solana.PublicKey
	CreatorVaultAddress           solana.PublicKey
	GlobalAddress                 solana.PublicKey
	EventAuthorityAddress         solana.PublicKey
	PumpProgramAddress            solana.PublicKey
	InitialSolDeposit             uint64
	TraderAccount                 solana.PrivateKey
	SolanaClient                  *rpc.Client
}

// CalculateTokenTradeAmount calculates how many tokens can be bought with given SOL amount
func CalculateTokenTradeAmount(initialSolDeposit uint64, purchaseAmountSOL float64) (uint64, uint64) {
	const INITIAL_VIRTUAL_SOL = 30.0
	const INITIAL_VIRTUAL_TOKENS = 1073000000.0

	solDepositedAmount := float64(initialSolDeposit) / float64(LamportsPerSOL)
	constantProduct := INITIAL_VIRTUAL_SOL * INITIAL_VIRTUAL_TOKENS

	currentVirtualSol := INITIAL_VIRTUAL_SOL + solDepositedAmount
	currentVirtualTokens := constantProduct / currentVirtualSol

	virtualSolAfterTrade := currentVirtualSol + purchaseAmountSOL
	virtualTokensAfterTrade := constantProduct / virtualSolAfterTrade

	tokensToAcquire := currentVirtualTokens - virtualTokensAfterTrade
	tokenAmountToAcquire := uint64(tokensToAcquire * 1_000_000)
	maxSolCostInLamports := uint64(purchaseAmountSOL * LamportsPerSOL * 1.20)

	return tokenAmountToAcquire, maxSolCostInLamports
}

// BuildTradeInstructionData creates the instruction data for a pump.fun buy transaction
func BuildTradeInstructionData(tokenAmountToAcquire, maxSolCostInLamports uint64) []byte {
	tradeInstructionData := make([]byte, 0, len(PUMPFUN_BUY_DISCRIMINATOR)+16)
	tradeInstructionData = append(tradeInstructionData, PUMPFUN_BUY_DISCRIMINATOR...)

	buffer := new(bytes.Buffer)
	binary.Write(buffer, binary.LittleEndian, tokenAmountToAcquire)
	binary.Write(buffer, binary.LittleEndian, maxSolCostInLamports)
	tradeInstructionData = append(tradeInstructionData, buffer.Bytes()...)

	return tradeInstructionData
}

// FindCreatorVaultPDA finds the creator vault Program Derived Address for a mint
func FindCreatorVaultPDA(mintAddress, pumpFunProgram solana.PublicKey) (solana.PublicKey, error) {
	programDerivedAddress, _, err := solana.FindProgramAddress(
		[][]byte{
			[]byte("vault"),
			mintAddress.Bytes(),
		},
		pumpFunProgram,
	)
	return programDerivedAddress, err
}

// FindCreatorVaultInAccountList searches for the creator vault in the full account list
func FindCreatorVaultInAccountList(creatorVaultPDA solana.PublicKey, fullAccountList [][]byte) solana.PublicKey {
	for _, accountBytes := range fullAccountList {
		publicKey := solana.PublicKeyFromBytes(accountBytes)
		if publicKey.Equals(creatorVaultPDA) {
			return publicKey
		}
	}
	return solana.PublicKey{}
}

// BuildTokenPurchaseTransaction creates a complete transaction for buying tokens
func BuildTokenPurchaseTransaction(params TokenTradeParams, purchaseAmountSOL float64) (*solana.Transaction, error) {
	// Get fresh blockhash
	recentBlockhash, err := params.SolanaClient.GetLatestBlockhash(context.TODO(), rpc.CommitmentProcessed)
	if err != nil {
		return nil, fmt.Errorf("failed to get fresh blockhash: %v", err)
	}

	// Calculate token amounts
	tokenAmountToAcquire, maxSolCostInLamports := CalculateTokenTradeAmount(params.InitialSolDeposit, purchaseAmountSOL)

	// Build instruction data
	tradeInstructionData := BuildTradeInstructionData(tokenAmountToAcquire, maxSolCostInLamports)

	// Find buyer's Associated Token Account
	buyerTokenAccount, _, err := solana.FindAssociatedTokenAddress(params.TraderAccount.PublicKey(), params.MintAddress)
	if err != nil {
		return nil, fmt.Errorf("could not derive buyer's ATA: %v", err)
	}

	// Build transaction
	transactionBuilder := solana.NewTransactionBuilder()

	// Add compute budget instructions
	transactionBuilder.AddInstruction(
		computebudget.NewSetComputeUnitLimitInstruction(400_000).Build(),
	).AddInstruction(
		computebudget.NewSetComputeUnitPriceInstruction(500_000).Build(),
	)

	// Add create ATA instruction
	transactionBuilder.AddInstruction(
		solana.NewInstruction(
			solana.SPLAssociatedTokenAccountProgramID,
			solana.AccountMetaSlice{
				{PublicKey: params.TraderAccount.PublicKey(), IsSigner: true, IsWritable: true},
				{PublicKey: buyerTokenAccount, IsSigner: false, IsWritable: true},
				{PublicKey: params.TraderAccount.PublicKey(), IsSigner: false, IsWritable: false},
				{PublicKey: params.MintAddress, IsSigner: false, IsWritable: false},
				{PublicKey: solana.SystemProgramID, IsSigner: false, IsWritable: false},
				{PublicKey: solana.TokenProgramID, IsSigner: false, IsWritable: false},
			},
			[]byte{1},
		),
	)

	// Add pump.fun buy instruction
	transactionBuilder.AddInstruction(
		solana.NewInstruction(
			params.PumpProgramAddress,
			solana.AccountMetaSlice{
				{PublicKey: params.GlobalAddress, IsSigner: false, IsWritable: false},
				{PublicKey: FEE_RECIPIENT, IsSigner: false, IsWritable: true},
				{PublicKey: params.MintAddress, IsSigner: false, IsWritable: true},
				{PublicKey: params.BondingCurveAddress, IsSigner: false, IsWritable: true},
				{PublicKey: params.AssociatedBondingCurveAddress, IsSigner: false, IsWritable: true},
				{PublicKey: buyerTokenAccount, IsSigner: false, IsWritable: true},
				{PublicKey: params.TraderAccount.PublicKey(), IsSigner: true, IsWritable: true},
				{PublicKey: solana.SystemProgramID, IsSigner: false, IsWritable: false},
				{PublicKey: solana.TokenProgramID, IsSigner: false, IsWritable: false},
				{PublicKey: params.CreatorVaultAddress, IsSigner: false, IsWritable: true},
				{PublicKey: params.EventAuthorityAddress, IsSigner: false, IsWritable: false},
				{PublicKey: params.PumpProgramAddress, IsSigner: false, IsWritable: false},
			},
			tradeInstructionData,
		),
	)

	// Set transaction properties
	transactionBuilder.SetFeePayer(params.TraderAccount.PublicKey())
	transactionBuilder.SetRecentBlockHash(recentBlockhash.Value.Blockhash)

	// Build the transaction
	transaction, err := transactionBuilder.Build()
	if err != nil {
		return nil, fmt.Errorf("failed to build transaction: %v", err)
	}

	return transaction, nil
}

// SignAndSendTransaction signs and sends a transaction
func SignAndSendTransaction(transaction *solana.Transaction, signerAccount solana.PrivateKey, client *rpc.Client) (solana.Signature, error) {
	// Sign the transaction
	_, err := transaction.Sign(
		func(key solana.PublicKey) *solana.PrivateKey {
			if signerAccount.PublicKey().Equals(key) {
				return &signerAccount
			}
			return nil
		},
	)
	if err != nil {
		return solana.Signature{}, fmt.Errorf("failed to sign transaction: %v", err)
	}

	// Send the transaction
	signature, err := client.SendTransactionWithOpts(
		context.TODO(),
		transaction,
		rpc.TransactionOpts{
			SkipPreflight:       true,
			PreflightCommitment: rpc.CommitmentProcessed,
		},
	)
	if err != nil {
		return solana.Signature{}, fmt.Errorf("failed to send transaction: %v", err)
	}

	return signature, nil
}

// ExecuteTokenPurchase is a high-level function that handles the complete token purchase process
func ExecuteTokenPurchase(params TokenTradeParams, purchaseAmountSOL float64) error {
	// Find creator vault PDA
	creatorVaultPDA, err := FindCreatorVaultPDA(params.MintAddress, params.PumpProgramAddress)
	if err != nil {
		return fmt.Errorf("failed to find creator vault PDA: %v", err)
	}
	params.CreatorVaultAddress = creatorVaultPDA

	// Build transaction
	transaction, err := BuildTokenPurchaseTransaction(params, purchaseAmountSOL)
	if err != nil {
		return fmt.Errorf("failed to build transaction: %v", err)
	}

	// Sign and send transaction
	signature, err := SignAndSendTransaction(transaction, params.TraderAccount, params.SolanaClient)
	if err != nil {
		return fmt.Errorf("failed to sign and send transaction: %v", err)
	}

	log.Printf("✔ Buy Transaction sent! Signature: %s", signature.String())
	log.Printf("🔍 View on Solscan: https://solscan.io/tx/%s", signature.String())

	return nil
}
