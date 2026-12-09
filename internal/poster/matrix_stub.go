// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !matrix

package poster

import (
	"context"
	"fmt"
	"log"

	"textaday/internal/model"
)

type MatrixPoster struct{}

func NewMatrixPoster(context.Context, string, string, string, string, string, string, *log.Logger) (*MatrixPoster, error) {
	return nil, fmt.Errorf("matrix support not built in; rebuild with the matrix tag")
}

func (p *MatrixPoster) Start(context.Context) error { return fmt.Errorf("matrix support not built in") }
func (p *MatrixPoster) Close() error                { return nil }
func (p *MatrixPoster) EnsureSpace(context.Context, string, string) (string, error) {
	return "", fmt.Errorf("matrix support not built in")
}
func (p *MatrixPoster) EnsureRoom(context.Context, model.StreamSpec) (string, error) {
	return "", fmt.Errorf("matrix support not built in")
}
func (p *MatrixPoster) AddRoomToSpace(context.Context, string, string) error {
	return fmt.Errorf("matrix support not built in")
}
func (p *MatrixPoster) RemoveRoomFromSpace(context.Context, string, string) error {
	return fmt.Errorf("matrix support not built in")
}
func (p *MatrixPoster) LeaveRoom(context.Context, string) error {
	return fmt.Errorf("matrix support not built in")
}
func (p *MatrixPoster) InviteUser(context.Context, string, string) error {
	return fmt.Errorf("matrix support not built in")
}
func (p *MatrixPoster) InviteUserToSpace(context.Context, string, string) error {
	return fmt.Errorf("matrix support not built in")
}
func (p *MatrixPoster) UserInRoom(context.Context, string, string) (bool, error) {
	return false, fmt.Errorf("matrix support not built in")
}
func (p *MatrixPoster) EnsureDMRoom(context.Context, string) (string, error) {
	return "", fmt.Errorf("matrix support not built in")
}

func (p *MatrixPoster) RegisterDMRoom(string, string)         {}
func (p *MatrixPoster) SetDMRoomHandler(func(string, string)) {}
func (p *MatrixPoster) SetPublicAdminUserIDs([]string)        {}
func (p *MatrixPoster) SetDMAdminUserIDs([]string)            {}
func (p *MatrixPoster) ReconcilePublicSpace(context.Context, string, string, string) error {
	return nil
}
func (p *MatrixPoster) NotifyManagement(context.Context, string) error {
	return fmt.Errorf("matrix support not built in")
}
func (p *MatrixPoster) Post(context.Context, model.Post) error {
	return fmt.Errorf("matrix support not built in")
}
func (p *MatrixPoster) PostMessages(context.Context, string, []string) error {
	return fmt.Errorf("matrix support not built in")
}
func (p *MatrixPoster) SetCommandHandler(func(context.Context, string) (string, error)) {}
func (p *MatrixPoster) SetCommandStreamHandler(func(context.Context, string, func(string) error) error) {
}
func (p *MatrixPoster) SetDMCommandHandler(func(context.Context, string, string) (string, error)) {}
func (p *MatrixPoster) SetDMCommandStreamHandler(func(context.Context, string, string, func(string) error) error) {
}
