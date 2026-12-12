package services

import (
	"context"
	"errors"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

var (
	ErrSourceNotFound = errors.New("source not found")
	ErrNoBalance      = errors.New("this source's provider doesn't report a balance")
)

// BalanceService reads provider balances every 15 minutes and on demand.
type BalanceService struct {
	repo        *repository.SourceRepository
	onRefreshed func(ctx context.Context, src models.ProxySource) // after a successful check only
	logger      *logger.Logger
}

func NewBalanceService(repo *repository.SourceRepository, onRefreshed func(ctx context.Context, src models.ProxySource), log *logger.Logger) *BalanceService {
	return &BalanceService{repo: repo, onRefreshed: onRefreshed, logger: log}
}

// Start checks every balancer source now and then every 15 minutes, until
// ctx is done.
func (s *BalanceService) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			s.refreshAll(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// refreshAll checks enabled balancer sources one at a time, keeping well
// under provider rate limits.
func (s *BalanceService) refreshAll(ctx context.Context) {
	sources, err := s.repo.List(ctx)
	if err != nil {
		s.logger.Warn("balance: list sources failed", "error", err)
		return
	}
	for _, src := range sources {
		if ctx.Err() != nil {
			return
		}
		if !src.Enabled || balancerOf(src) == nil {
			continue
		}
		if _, err := s.refresh(ctx, src); err != nil {
			s.logger.Warn("balance: save failed", "source_id", src.ID, "error", err)
		}
	}
}

// RefreshNow checks one source's balance and returns the updated source.
// A provider error is stored on the source, not returned.
func (s *BalanceService) RefreshNow(ctx context.Context, id int) (*models.ProxySource, error) {
	src, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if src == nil {
		return nil, ErrSourceNotFound
	}
	if balancerOf(*src) == nil {
		return nil, ErrNoBalance
	}
	return s.refresh(ctx, *src)
}

func (s *BalanceService) refresh(ctx context.Context, src models.ProxySource) (*models.ProxySource, error) {
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	meters, checkErr := balancerOf(src).Balance(cctx, src.ProviderConfig)
	cancel()
	if checkErr != nil {
		s.logger.Warn("balance: check failed", "source_id", src.ID, "provider", src.Provider, "error", checkErr)
	}
	if err := s.repo.SetBalance(ctx, src.ID, meters, checkErr); err != nil {
		return nil, err
	}
	updated, err := s.repo.GetByID(ctx, src.ID)
	if err != nil || updated == nil {
		return nil, errors.Join(ErrSourceNotFound, err)
	}
	if checkErr == nil && s.onRefreshed != nil {
		s.onRefreshed(ctx, *updated)
	}
	return updated, nil
}

func balancerOf(src models.ProxySource) providers.Balancer {
	if src.Provider == "" {
		return nil
	}
	p, err := providers.Get(src.Provider)
	if err != nil {
		return nil
	}
	b, _ := p.(providers.Balancer)
	return b
}
