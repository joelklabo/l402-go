package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/joelklabo/l402-go"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	endpoint := "https://maximumsats.com/api/dvm?prompt=hello"

	result, err := l402.Fetch(ctx, http.DefaultClient, nil, func() (*http.Request, error) {
		return http.NewRequest("GET", endpoint, nil)
	}, l402.Options{AutoPay: false})
	if err != nil {
		panic(err)
	}

	if result.Status == http.StatusPaymentRequired && result.Challenge != nil {
		fmt.Printf("Payment required!\n")
		fmt.Printf("  Amount: %d sats\n", result.Challenge.AmountSats)
		fmt.Printf("  Invoice: %s\n", result.Challenge.Invoice)
		fmt.Printf("  Payment Hash: %s\n", result.Challenge.PaymentHash)
		fmt.Printf("\nPay the invoice and retry with:\n")
		fmt.Printf("  curl -H 'X-Payment-Hash: %s' '%s'\n", result.Challenge.PaymentHash, endpoint)
	} else {
		fmt.Printf("Status: %d\n", result.Status)
		fmt.Printf("Body: %s\n", result.Body)
	}
}
