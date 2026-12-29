package control

import (
	"context"
	"fons.dev/fons/internal/storage"
)

// Repository is scoped to one physical store, Application and Host epoch.
// Write methods require the caller to have taken the appropriate commit gate.
// Bootstrap Seed is called with business admission closed. A nonnil Tx must
// originate from the same Database; nil opens a short read transaction.
type Repository interface {
	Seed(context.Context, Seed) error
	Modules(context.Context) ([]Module, error)
	View(context.Context, storage.Tx, string, string) (View, error)
	Observe(context.Context, Observation) error
	StageModuleChange(context.Context, ModuleChange) (Operation, bool, error)
	StageMaintenance(context.Context, string, string, string, string) (Operation, bool, error)
	ApplyModuleChange(context.Context, ModuleChange) (Operation, error)
	FinishOperation(context.Context, string, string, string, string) (Operation, error)
	Operation(context.Context, string) (Operation, error)
	PendingOperations(context.Context) ([]Operation, error)
	Window(context.Context, storage.Tx, string) (Window, error)
	Receipt(context.Context, storage.Tx, ReceiptKey) (Receipt, error)
	PutReceipt(context.Context, storage.Tx, Receipt) error
	CleanupReceipts(context.Context, string, int64) (int64, error)
}
