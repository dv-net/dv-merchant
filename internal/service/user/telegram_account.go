package user

import (
	"context"

	"github.com/dv-net/dv-merchant/internal/models"
)

type TelegramAccount interface {
	GenerateTgLink(context.Context, *models.User) (string, error)
	InitTgInUnlink(context.Context, *models.User) error
	ConfirmTgUnlink(context.Context, *models.User, string) error
}

func (s *Service) InitTgInUnlink(ctx context.Context, user *models.User) error {
	ctx, token, err := s.cloudBearer(ctx, user)
	if err != nil {
		return err
	}
	if !user.ProcessingOwnerID.Valid {
		return ErrOwnerIDIsNotSet
	}

	return s.dvAuth.UnlinkOwnerTg(ctx, user.ProcessingOwnerID.UUID, token)
}

func (s *Service) ConfirmTgUnlink(ctx context.Context, user *models.User, otp string) error {
	ctx, token, err := s.cloudBearer(ctx, user)
	if err != nil {
		return err
	}

	return s.dvAuth.ConfirmUnlinkTg(ctx, otp, token)
}

func (s *Service) GenerateTgLink(ctx context.Context, user *models.User) (string, error) {
	ctx, token, err := s.cloudBearer(ctx, user)
	if err != nil {
		return "", err
	}

	res, err := s.dvAuth.InitOwnerTg(ctx, token)
	if err != nil {
		return "", err
	}

	return res.Link, nil
}
