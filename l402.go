package l402

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type Challenge struct {
	Invoice     string
	PaymentHash string
	AmountSats  int64
	Message     string
}

type Options struct {
	AutoPay            bool
	MaxSats            int64
	AllowUnknownAmount bool
	RetryBackoff       []time.Duration
}

type Result struct {
	Status    int
	Headers   http.Header
	Body      []byte
	Challenge *Challenge
	Paid      bool
}

type Wallet interface {
	PayInvoice(ctx context.Context, invoice string) (preimage string, err error)
}

var reL402Invoice = regexp.MustCompile(`(?i)\binvoice="([^"]+)"`)

func ParseChallenge(status int, headers http.Header, body []byte) (*Challenge, error) {
	if status != http.StatusPaymentRequired {
		return nil, fmt.Errorf("l402: not a 402 response (status=%d)", status)
	}

	type protoL402 struct {
		PaymentHash    string `json:"payment_hash"`
		PaymentRequest string `json:"payment_request"`
		PriceSats      int64  `json:"price_sats"`
	}
	type challengeJSON struct {
		Invoice        string `json:"invoice"`
		PaymentHash    string `json:"payment_hash"`
		AmountSats     int64  `json:"amount_sats"`
		Message        string `json:"message"`
		PaymentRequest string `json:"payment_request"`
		PriceSats      int64  `json:"price_sats"`
		Protocols      struct {
			L402 protoL402 `json:"l402"`
		} `json:"protocols"`
		L402 protoL402 `json:"l402"`
	}

	var cj challengeJSON
	_ = json.Unmarshal(body, &cj)

	inv := strings.TrimSpace(cj.Invoice)
	if inv == "" {
		inv = strings.TrimSpace(cj.PaymentRequest)
	}
	if inv == "" {
		wa := headers.Get("WWW-Authenticate")
		if m := reL402Invoice.FindStringSubmatch(wa); len(m) == 2 {
			inv = strings.TrimSpace(m[1])
		}
	}
	ph := strings.TrimSpace(cj.PaymentHash)
	if ph == "" {
		ph = strings.TrimSpace(cj.Protocols.L402.PaymentHash)
	}
	if ph == "" {
		ph = strings.TrimSpace(cj.L402.PaymentHash)
	}

	amount := cj.AmountSats
	if amount == 0 {
		amount = cj.PriceSats
	}
	if amount == 0 {
		amount = cj.Protocols.L402.PriceSats
	}
	if amount == 0 {
		amount = cj.L402.PriceSats
	}

	if inv == "" {
		return nil, errors.New("l402: missing invoice in JSON and WWW-Authenticate")
	}
	if ph == "" || strings.EqualFold(ph, "undefined") || strings.EqualFold(ph, "null") {
		return nil, fmt.Errorf("l402: missing payment_hash (got %q)", ph)
	}

	msg := strings.TrimSpace(cj.Message)
	return &Challenge{
		Invoice:     inv,
		PaymentHash: ph,
		AmountSats:  amount,
		Message:     msg,
	}, nil
}

func isPaymentNotConfirmed(body []byte) bool {
	s := strings.ToLower(string(body))
	return strings.Contains(s, "payment not found") || strings.Contains(s, "not yet confirmed")
}

func Fetch(ctx context.Context, httpClient *http.Client, w Wallet, makeReq func() (*http.Request, error), opt Options) (*Result, error) {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	if opt.MaxSats <= 0 {
		opt.MaxSats = 1000
	}
	if len(opt.RetryBackoff) == 0 {
		opt.RetryBackoff = []time.Duration{0, 250 * time.Millisecond, 750 * time.Millisecond, 1500 * time.Millisecond}
	}

	doOnce := func(extraHeaders map[string]string) (*Result, error) {
		req, err := makeReq()
		if err != nil {
			return nil, err
		}
		req = req.WithContext(ctx)
		for k, v := range extraHeaders {
			if v == "" {
				continue
			}
			if strings.EqualFold(k, "Authorization") && strings.TrimSpace(req.Header.Get("Authorization")) != "" {
				continue
			}
			req.Header.Set(k, v)
		}

		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()

		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		return &Result{
			Status:  resp.StatusCode,
			Headers: resp.Header.Clone(),
			Body:    bytes.TrimSpace(b),
		}, nil
	}

	r0, err := doOnce(nil)
	if err != nil {
		return nil, err
	}
	if r0.Status != http.StatusPaymentRequired || !opt.AutoPay {
		if r0.Status == http.StatusPaymentRequired {
			ch, chErr := ParseChallenge(r0.Status, r0.Headers, r0.Body)
			if chErr == nil {
				r0.Challenge = ch
			}
		}
		return r0, nil
	}

	ch, err := ParseChallenge(r0.Status, r0.Headers, r0.Body)
	if err != nil {
		return nil, err
	}
	r0.Challenge = ch

	if ch.AmountSats == 0 && !opt.AllowUnknownAmount {
		return nil, errors.New("l402: refusing to auto-pay challenge with unknown amount")
	}
	if ch.AmountSats > opt.MaxSats {
		return nil, fmt.Errorf("l402: refusing to auto-pay %d sats (max %d)", ch.AmountSats, opt.MaxSats)
	}

	if w == nil {
		return nil, errors.New("l402: auto-pay requested but wallet is nil")
	}
	if _, err := w.PayInvoice(ctx, ch.Invoice); err != nil {
		return nil, fmt.Errorf("l402: paying invoice failed: %w", err)
	}

	extra := map[string]string{
		"X-Payment-Hash": ch.PaymentHash,
		"Authorization":  "L402 " + ch.PaymentHash,
		"Cache-Control":  "no-cache",
		"Pragma":         "no-cache",
	}

	var last *Result
	for i, d := range opt.RetryBackoff {
		if i > 0 && d > 0 {
			t := time.NewTimer(d)
			select {
			case <-ctx.Done():
				t.Stop()
				return nil, ctx.Err()
			case <-t.C:
			}
		}
		ri, err := doOnce(extra)
		if err != nil {
			return nil, err
		}
		ri.Paid = true
		ri.Challenge = ch
		last = ri
		if ri.Status != http.StatusPaymentRequired {
			return ri, nil
		}
		if !isPaymentNotConfirmed(ri.Body) {
			return ri, nil
		}
	}
	if last != nil {
		return last, nil
	}
	return nil, errors.New("l402: unexpected retry state")
}
