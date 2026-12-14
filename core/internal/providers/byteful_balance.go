package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// Balance reports the account credit, residential/mobile traffic left and
// ISP/datacenter expiry, for the proxy types this source uses.
func (b *byteful) Balance(ctx context.Context, raw json.RawMessage) ([]Meter, error) {
	c, err := b.parse(raw)
	if err != nil {
		return nil, err
	}
	data, err := b.getData(ctx, c, "customer/retrieve", url.Values{})
	if err != nil {
		return nil, fmt.Errorf("byteful balance: %w", err)
	}
	var cust struct {
		CreditBalance        int64    `json:"credit_balance"`
		ResidentialBytesLeft int64    `json:"residential_bytes_left"`
		MobileBytesLeft      int64    `json:"mobile_bytes_left"`
		ActiveServiceTypes   []string `json:"active_service_types"`
	}
	if err := json.Unmarshal(data, &cust); err != nil {
		return nil, fmt.Errorf("byteful balance: unexpected response: %w", err)
	}
	// Currency left empty: the API only says "in cents".
	meters := []Meter{{Key: "credit", Label: "Credit", Kind: MeterMoney, Value: &cust.CreditBalance}}
	uses := func(t string) bool {
		return slices.Contains(c.ProxyTypes, t) && slices.Contains(cust.ActiveServiceTypes, t)
	}

	if uses("residential") {
		m := Meter{Key: "residential_bytes", Label: "Residential traffic", Kind: MeterBytes, Value: &cust.ResidentialBytesLeft}
		// The summary adds the plan size; without it the meter still has its value.
		if data, err := b.getData(ctx, c, "residential/summary", url.Values{}); err == nil {
			var sum struct {
				Bytes     *int64 `json:"residential_bytes"`
				BytesLeft *int64 `json:"residential_bytes_left"`
			}
			if json.Unmarshal(data, &sum) == nil {
				m.Limit = sum.Bytes
				if sum.BytesLeft != nil {
					m.Value = sum.BytesLeft
				}
			}
		}
		meters = append(meters, m)
	}
	if uses("mobile") {
		meters = append(meters, Meter{Key: "mobile_bytes", Label: "Mobile traffic", Kind: MeterBytes, Value: &cust.MobileBytesLeft})
	}
	for _, t := range []string{"isp", "datacenter"} {
		if !slices.Contains(c.ProxyTypes, t) {
			continue
		}
		exp, err := b.earliestExpiry(ctx, c, t)
		if err != nil {
			return nil, fmt.Errorf("byteful %s services: %w", t, err)
		}
		if exp != nil {
			label := map[string]string{"isp": "ISP plan", "datacenter": "Datacenter plan"}[t]
			meters = append(meters, Meter{Key: t + "_expiry", Label: label, Kind: MeterDate, Date: exp})
		}
	}
	return meters, nil
}

// earliestExpiry returns the soonest expiry among active services of type t,
// or nil when there are none.
func (b *byteful) earliestExpiry(ctx context.Context, c bytefulConfig, t string) (*time.Time, error) {
	var earliest *time.Time
	for page := 1; page <= bytefulMaxPages; page++ {
		q := url.Values{
			"service_type":   {t},
			"service_status": {"active"},
			"page":           {strconv.Itoa(page)},
			"per_page":       {strconv.Itoa(bytefulPerPage)},
		}
		data, err := b.getData(ctx, c, "service/search", q)
		if err != nil {
			return nil, err
		}
		var services []struct {
			Expiry string `json:"service_expiry_datetime"`
		}
		if err := json.Unmarshal(data, &services); err != nil {
			return nil, fmt.Errorf("unexpected response: %w", err)
		}
		for _, s := range services {
			if s.Expiry == "" {
				continue
			}
			when, err := parseBytefulTime(s.Expiry)
			if err != nil {
				return nil, err
			}
			if earliest == nil || when.Before(*earliest) {
				earliest = &when
			}
		}
		if len(services) < bytefulPerPage {
			break
		}
	}
	return earliest, nil
}

// parseBytefulTime reads the API's "2023-10-12 10:00:00" (no zone: UTC) or
// RFC 3339.
func parseBytefulTime(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	t, err := time.ParseInLocation(time.DateTime, s, time.UTC)
	if err != nil {
		return time.Time{}, fmt.Errorf("unexpected date %q", s)
	}
	return t, nil
}
