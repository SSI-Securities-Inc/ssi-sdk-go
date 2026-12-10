package portfolio

import (
	"strings"

	ssi "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/logger"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/util"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/transport"
)

var portfolioLog = logger.New("ssi_sdk.services.portfolio")

const (
	epAccountBalance = "/api/v3/trading/accountBalance"
	epAccountPPMMR   = "/api/v3/trading/ppmmrAccount"
	epPositions      = "/api/v3/trading/position"
	epOrderHistory   = "/api/v3/trading/orderBook"
)

// Service provides portfolio operations.
type Service struct {
	rest     *transport.RestClient
	clientID string
}

func NewService(rest *transport.RestClient, clientID string) *Service {
	return &Service{rest: rest, clientID: clientID}
}

func (s *Service) getBalance(accountNo string) (*AccountBalance, error) {
	params := (&AccountBalanceRequest{ClientID: s.clientID, AccountNo: accountNo}).ToMap()
	data, err := s.rest.Get(epAccountBalance, params, nil)
	if err != nil {
		portfolioLog.Error("Failed to fetch balance: %v", err)
		return nil, err
	}
	return AccountBalanceFromMap(data), nil
}

// GetEquityBalance returns the equity balance, or nil when the account has no equity section.
func (s *Service) GetEquityBalance(accountNo string) (*EquityAccountBalance, error) {
	if err := ssi.RequireNonEmpty(accountNo, "accountNo"); err != nil {
		return nil, err
	}
	balance, err := s.getBalance(accountNo)
	if err != nil {
		return nil, err
	}
	return balance.Equity, nil
}

// GetDerivativeBalance returns the derivative balance, or nil when the account has none.
func (s *Service) GetDerivativeBalance(accountNo string) (*DerivativeAccountBalance, error) {
	if err := ssi.RequireNonEmpty(accountNo, "accountNo"); err != nil {
		return nil, err
	}
	balance, err := s.getBalance(accountNo)
	if err != nil {
		return nil, err
	}
	return balance.Derivative, nil
}

// OrderBookOption sets an optional filter of an order book query (see GetTodayOrdersWithOptions).
// Without options the request is the same as before: no symbol and no orderStatus is sent.
type OrderBookOption func(*orderBookOptions)

type orderBookOptions struct {
	symbol      string
	orderStatus string
}

// WithSymbol asks the server to filter the order book by symbol. A blank value is not sent. The
// value is passed to the server as is (after trimming); the SDK does not validate it.
func WithSymbol(symbol string) OrderBookOption {
	return func(o *orderBookOptions) { o.symbol = strings.TrimSpace(symbol) }
}

// WithOrderStatus asks the server to filter the order book by order status. A blank value is not
// sent. The value is passed to the server as is (after trimming); the SDK does not validate it.
func WithOrderStatus(orderStatus string) OrderBookOption {
	return func(o *orderBookOptions) { o.orderStatus = strings.TrimSpace(orderStatus) }
}

func resolveOrderBookOptions(opts []OrderBookOption) orderBookOptions {
	var o orderBookOptions
	for _, apply := range opts {
		if apply != nil {
			apply(&o)
		}
	}
	return o
}

// PositionOption sets an optional parameter of a positions query (see
// GetEquityPositionsWithOptions).
type PositionOption func(*positionOptions)

type positionOptions struct {
	querySummary bool
}

// WithQuerySummary sets the querySummary query parameter. The default (no option) is true, as
// before. The value is passed to the server as is: the SDK does not interpret querySummary=false.
func WithQuerySummary(querySummary bool) PositionOption {
	return func(o *positionOptions) { o.querySummary = querySummary }
}

func resolvePositionOptions(opts []PositionOption) positionOptions {
	o := positionOptions{querySummary: true}
	for _, apply := range opts {
		if apply != nil {
			apply(&o)
		}
	}
	return o
}

func (s *Service) getOrderBook(accountNo, fromDate, toDate string, opts orderBookOptions) (*OrderBook, error) {
	params := (&OrderBookRequest{
		AccountNo:   accountNo,
		FromDate:    fromDate,
		ToDate:      toDate,
		Page:        ssi.DefaultPage,
		Size:        ssi.DefaultSize,
		Symbol:      opts.symbol,
		OrderStatus: opts.orderStatus,
	}).ToMap()
	data, err := s.rest.Get(epOrderHistory, params, nil)
	if err != nil {
		portfolioLog.Error("Failed to fetch order book: %v", err)
		return nil, err
	}
	return OrderBookFromMap(data), nil
}

// GetTodayOrders lists today's orders.
func (s *Service) GetTodayOrders(accountNo string) ([]Order, error) {
	return s.GetTodayOrdersWithOptions(accountNo)
}

// GetTodayOrdersWithOptions is GetTodayOrders with optional filters (WithSymbol,
// WithOrderStatus). With no options it sends the same request as GetTodayOrders.
func (s *Service) GetTodayOrdersWithOptions(accountNo string, opts ...OrderBookOption) ([]Order, error) {
	if err := ssi.RequireNonEmpty(accountNo, "accountNo"); err != nil {
		return nil, err
	}
	today := util.TodayDateStr()
	ob, err := s.getOrderBook(accountNo, today, today, resolveOrderBookOptions(opts))
	if err != nil {
		return nil, err
	}
	return ob.Orders, nil
}

// GetHistoricalOrders lists orders within a date range ("YYYY/MM/DD").
func (s *Service) GetHistoricalOrders(accountNo, fromDate, toDate string) ([]Order, error) {
	return s.GetHistoricalOrdersWithOptions(accountNo, fromDate, toDate)
}

// GetHistoricalOrdersWithOptions is GetHistoricalOrders with optional filters (WithSymbol,
// WithOrderStatus). With no options it sends the same request as GetHistoricalOrders.
func (s *Service) GetHistoricalOrdersWithOptions(accountNo, fromDate, toDate string, opts ...OrderBookOption) ([]Order, error) {
	if err := ssi.RequireNonEmpty(accountNo, "accountNo"); err != nil {
		return nil, err
	}
	if err := ssi.RequireNonEmpty(fromDate, "fromDate"); err != nil {
		return nil, err
	}
	if err := ssi.RequireNonEmpty(toDate, "toDate"); err != nil {
		return nil, err
	}
	ob, err := s.getOrderBook(accountNo, fromDate, toDate, resolveOrderBookOptions(opts))
	if err != nil {
		return nil, err
	}
	return ob.Orders, nil
}

func (s *Service) getPositions(accountNo string, opts positionOptions) (*Position, error) {
	params := (&PositionsRequest{ClientID: s.clientID, AccountNo: accountNo, QuerySummary: opts.querySummary}).ToMap()
	data, err := s.rest.Get(epPositions, params, nil)
	if err != nil {
		portfolioLog.Error("Failed to fetch positions: %v", err)
		return nil, err
	}
	return PositionFromMap(data, accountNo), nil
}

// GetEquityPositions lists equity positions (nil when the account has none).
func (s *Service) GetEquityPositions(accountNo string) ([]EquityPosition, error) {
	return s.GetEquityPositionsWithOptions(accountNo)
}

// GetEquityPositionsWithOptions is GetEquityPositions with optional parameters (WithQuerySummary).
// With no options it sends the same request as GetEquityPositions (querySummary=true).
func (s *Service) GetEquityPositionsWithOptions(accountNo string, opts ...PositionOption) ([]EquityPosition, error) {
	if err := ssi.RequireNonEmpty(accountNo, "accountNo"); err != nil {
		return nil, err
	}
	position, err := s.getPositions(accountNo, resolvePositionOptions(opts))
	if err != nil {
		return nil, err
	}
	return position.Equity, nil
}

// GetDerivativePositions returns open and closed derivative positions (nil when the account has
// none).
func (s *Service) GetDerivativePositions(accountNo string) (*AllDerivativePosition, error) {
	return s.GetDerivativePositionsWithOptions(accountNo)
}

// GetDerivativePositionsWithOptions is GetDerivativePositions with optional parameters
// (WithQuerySummary). With no options it sends the same request as GetDerivativePositions.
func (s *Service) GetDerivativePositionsWithOptions(accountNo string, opts ...PositionOption) (*AllDerivativePosition, error) {
	if err := ssi.RequireNonEmpty(accountNo, "accountNo"); err != nil {
		return nil, err
	}
	position, err := s.getPositions(accountNo, resolvePositionOptions(opts))
	if err != nil {
		return nil, err
	}
	return position.Derivative, nil
}

func (s *Service) GetOpenDerivativePositions(accountNo string) ([]DerivativePosition, error) {
	return s.GetOpenDerivativePositionsWithOptions(accountNo)
}

// GetOpenDerivativePositionsWithOptions is GetOpenDerivativePositions with optional parameters
// (WithQuerySummary).
func (s *Service) GetOpenDerivativePositionsWithOptions(accountNo string, opts ...PositionOption) ([]DerivativePosition, error) {
	all, err := s.GetDerivativePositionsWithOptions(accountNo, opts...)
	if err != nil || all == nil {
		return nil, err
	}
	return all.OpenPositions, nil
}

func (s *Service) GetClosedDerivativePositions(accountNo string) ([]DerivativePosition, error) {
	return s.GetClosedDerivativePositionsWithOptions(accountNo)
}

// GetClosedDerivativePositionsWithOptions is GetClosedDerivativePositions with optional
// parameters (WithQuerySummary).
func (s *Service) GetClosedDerivativePositionsWithOptions(accountNo string, opts ...PositionOption) ([]DerivativePosition, error) {
	all, err := s.GetDerivativePositionsWithOptions(accountNo, opts...)
	if err != nil || all == nil {
		return nil, err
	}
	return all.ClosedPositions, nil
}

func (s *Service) getPPMMR(accountNo string) (*PPMMR, error) {
	params := (&PPMMRRequest{AccountNo: accountNo}).ToMap()
	data, err := s.rest.Get(epAccountPPMMR, params, nil)
	if err != nil {
		portfolioLog.Error("Failed to fetch PPMMR: %v", err)
		return nil, err
	}
	return PPMMRFromMap(data), nil
}

// GetEquityPPMMR returns the equity purchasing power data (nil when the account has none).
func (s *Service) GetEquityPPMMR(accountNo string) (*EquityPPMMR, error) {
	if err := ssi.RequireNonEmpty(accountNo, "accountNo"); err != nil {
		return nil, err
	}
	ppmmr, err := s.getPPMMR(accountNo)
	if err != nil {
		return nil, err
	}
	return ppmmr.Equity, nil
}

// GetDerivativePPMMR returns the derivative purchasing power data (nil when the account has none).
func (s *Service) GetDerivativePPMMR(accountNo string) (*DerivativePPMMR, error) {
	if err := ssi.RequireNonEmpty(accountNo, "accountNo"); err != nil {
		return nil, err
	}
	ppmmr, err := s.getPPMMR(accountNo)
	if err != nil {
		return nil, err
	}
	return ppmmr.Derivative, nil
}
