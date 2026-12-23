package service

import (
	"context"

	"github.com/samber/lo"
	"gorm.io/gorm"
	"llmio/models"
)

func ModelsByTypes(ctx context.Context, modelTypes ...string) ([]models.Model, error) {
	allProviders, err := gorm.G[models.Provider](models.DB).Find(ctx)
	if err != nil {
		return nil, err
	}

	providerIDs := make([]uint, 0, len(allProviders))
	for _, p := range allProviders {
		for _, mt := range modelTypes {
			if p.SupportsType(mt) {
				providerIDs = append(providerIDs, p.ID)
				break
			}
		}
	}
	if len(providerIDs) == 0 {
		return []models.Model{}, nil
	}

	modelWithProviders, err := gorm.G[models.ModelWithProvider](models.DB).Where("provider_id IN ?", providerIDs).Find(ctx)
	if err != nil {
		return nil, err
	}

	modelIDs := lo.Map(modelWithProviders, func(mp models.ModelWithProvider, _ int) uint { return mp.ModelID })
	if len(modelIDs) == 0 {
		return []models.Model{}, nil
	}

	result, err := gorm.G[models.Model](models.DB).Where("id IN ?", modelIDs).Find(ctx)
	if err != nil {
		return nil, err
	}
	return result, nil
}
