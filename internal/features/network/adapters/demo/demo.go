// Package demo is a built-in network to look at until there is a real source.
package demo

import (
	"context"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type Source struct{}

func (Source) Network(context.Context) (domain.Network, error) {
	return domain.Network{
		Machines: []domain.Machine{
			{ID: "server-1", Name: "server 1", Kind: domain.Server},
			{ID: "server-2", Name: "server 2", Kind: domain.Server},
			{ID: "laptop", Name: "laptop", Kind: domain.Device},
			{ID: "phone", Name: "phone", Kind: domain.Device},
			{ID: "desktop", Name: "desktop", Kind: domain.Device},
		},
		Links: []domain.Link{
			{From: "server-1", To: "server-2"},
			{From: "server-1", To: "laptop"},
			{From: "server-1", To: "phone"},
			{From: "server-2", To: "desktop"},
		},
	}, nil
}
