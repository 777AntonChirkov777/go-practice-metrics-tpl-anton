package shutdown

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// Signals возвращает сигналы, по которым агент и сервер начинают штатную
// остановку: SIGTERM, SIGINT и SIGQUIT.
func Signals() []os.Signal {
	return []os.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT}
}

// NotifyContext возвращает контекст, производный от parent, который отменяется
// при получении любого сигнала из Signals, и функцию stop, снимающую перехват.
//
// Пока перехват действует, сигналы не завершают процесс, а только отменяют
// контекст. Поэтому вызывающий код должен вызвать stop сразу после первого
// уведомления, до начала остановки: тогда повторный сигнал обработается
// средой Go по умолчанию и немедленно завершит процесс, если штатная
// остановка затянулась.
func NotifyContext(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, Signals()...)
}
