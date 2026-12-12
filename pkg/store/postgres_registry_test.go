package store

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestFKViolation(t *testing.T) {
	fk := &pgconn.PgError{Code: pgForeignKeyViolation, ConstraintName: fkPaymentLinksTrans}
	tests := []struct {
		name       string
		err        error
		constraint string
		want       bool
	}{
		{name: "match", err: fk, constraint: fkPaymentLinksTrans, want: true},
		{name: "wrapped", err: fmt.Errorf("x: %w", fk), constraint: fkPaymentLinksTrans, want: true},
		{name: "other constraint", err: fk, constraint: fkPaymentLinksMemb},
		{name: "other code", err: &pgconn.PgError{Code: "23505", ConstraintName: fkPaymentLinksTrans}, constraint: fkPaymentLinksTrans},
		{name: "not a pg error", err: errors.New("boom"), constraint: fkPaymentLinksTrans},
		{name: "nil", constraint: fkPaymentLinksTrans},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fkViolation(tt.err, tt.constraint); got != tt.want {
				t.Errorf("fkViolation = %v, want %v", got, tt.want)
			}
		})
	}
}
