package weex

import (
	"fmt"
	"log"
	"os"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

var (
	tradeName_Spot    = "WEEX_SPOT"
	tradeName_Futures = "WEEX_FUTURES"
)

// ===============SPOT=================

type SpotClient struct {
	apiKey     string
	secretKey  string
	passphrase string
	keyType    string
	BaseURL    string
	UserAgent  string
	Proxy      string
	BrokerID   string
	Debug      bool
	logger     *log.Logger
	TimeOffset int64
}

func (c *SpotClient) SetProxy(proxy string)  { c.Proxy = proxy }
func (c *SpotClient) SetUserAgent(ua string) { c.UserAgent = ua }
func (c *SpotClient) SetDebug(v bool)        { c.Debug = v }
func (c *SpotClient) SetBrokerID(id string)  { c.BrokerID = id }
func (c *SpotClient) SetTimeOffset(ms int64) { c.TimeOffset = ms }

func (c *SpotClient) debug(format string, v ...interface{}) {
	if c.Debug {
		c.logger.Printf(format, v...)
	}
}

func NewSpotClient(apiKey, secretKey, passphrase string) *SpotClient {
	return &SpotClient{
		apiKey:     apiKey,
		secretKey:  secretKey,
		passphrase: passphrase,
		keyType:    utils.KeyTypeHmacBase64,
		BaseURL:    utils.GetEndpoint(tradeName_Spot),
		UserAgent:  "Onetrades/golang",
		logger:     log.New(os.Stderr, fmt.Sprintf("%s-onetrades ", tradeName_Spot), log.LstdFlags),
	}
}

func (c *SpotClient) NewGetInstrumentsInfo() *spot_getInstrumentsInfo {
	return &spot_getInstrumentsInfo{callAPI: c.callAPI}
}

func (c *SpotClient) NewGetAccountInfo() *getAccountInfo {
	return &getAccountInfo{callAPI: c.callAPI}
}

func (c *SpotClient) NewGetBalance() *spot_getBalance {
	return &spot_getBalance{callAPI: c.callAPI}
}

func (c *SpotClient) NewPlaceOrder() *spot_placeOrder {
	return &spot_placeOrder{callAPI: c.callAPI, brokerID: c.BrokerID}
}

func (c *SpotClient) NewGetOrderList() *spot_getOrderList {
	return &spot_getOrderList{callAPI: c.callAPI}
}

func (c *SpotClient) NewCancelOrder() *spot_cancelOrder {
	return &spot_cancelOrder{callAPI: c.callAPI}
}

func (c *SpotClient) NewOrdersHistory() *spot_ordersHistory {
	return &spot_ordersHistory{callAPI: c.callAPI}
}

func (c *SpotClient) NewSignAuthStream() *signAuthStream {
	return &signAuthStream{sec: c.secretKey}
}

// ===============FUTURES=================

type FuturesClient struct {
	apiKey     string
	secretKey  string
	passphrase string
	keyType    string
	BaseURL    string
	UserAgent  string
	Proxy      string
	BrokerID   string
	Debug      bool
	logger     *log.Logger
	TimeOffset int64
}

func (c *FuturesClient) SetProxy(proxy string)  { c.Proxy = proxy }
func (c *FuturesClient) SetUserAgent(ua string) { c.UserAgent = ua }
func (c *FuturesClient) SetDebug(v bool)        { c.Debug = v }
func (c *FuturesClient) SetBrokerID(id string)  { c.BrokerID = id }
func (c *FuturesClient) SetTimeOffset(ms int64) { c.TimeOffset = ms }

func (c *FuturesClient) debug(format string, v ...interface{}) {
	if c.Debug {
		c.logger.Printf(format, v...)
	}
}

func NewFuturesClient(apiKey, secretKey, passphrase string) *FuturesClient {
	return &FuturesClient{
		apiKey:     apiKey,
		secretKey:  secretKey,
		passphrase: passphrase,
		keyType:    utils.KeyTypeHmacBase64,
		BaseURL:    utils.GetEndpoint(tradeName_Futures),
		UserAgent:  "Onetrades/golang",
		logger:     log.New(os.Stderr, fmt.Sprintf("%s-onetrades ", tradeName_Futures), log.LstdFlags),
	}
}

func (c *FuturesClient) NewGetInstrumentsInfo() *futures_getInstrumentsInfo {
	return &futures_getInstrumentsInfo{callAPI: c.callAPI}
}

func (c *FuturesClient) NewGetPositionMode() *futures_getPositionMode {
	return &futures_getPositionMode{callAPI: c.callAPI}
}

func (c *FuturesClient) NewSetPositionMode() *futures_setPositionMode {
	return &futures_setPositionMode{callAPI: c.callAPI}
}

func (c *FuturesClient) NewGetMarginMode() *futures_getMarginMode {
	return &futures_getMarginMode{callAPI: c.callAPI, account: c.accountKey()}
}

func (c *FuturesClient) NewSetMarginMode() *futures_setMarginMode {
	return &futures_setMarginMode{callAPI: c.callAPI, account: c.accountKey()}
}

func (c *FuturesClient) NewGetBalance() *futures_getBalance {
	return &futures_getBalance{callAPI: c.callAPI}
}

func (c *FuturesClient) NewPlaceOrder() *futures_placeOrder {
	return &futures_placeOrder{callAPI: c.callAPI, brokerID: c.BrokerID}
}

func (c *FuturesClient) NewGetPositions() *futures_getPositions {
	return &futures_getPositions{callAPI: c.callAPI}
}

func (c *FuturesClient) NewGetOrderList() *futures_getOrderList {
	return &futures_getOrderList{callAPI: c.callAPI}
}

func (c *FuturesClient) NewCancelOrder() *futures_cancelOrder {
	return &futures_cancelOrder{callAPI: c.callAPI}
}

func (c *FuturesClient) NewCancelOrders() *futures_cancelOrders {
	return &futures_cancelOrders{callAPI: c.callAPI}
}

func (c *FuturesClient) NewOrdersHistory() *futures_ordersHistory {
	return &futures_ordersHistory{callAPI: c.callAPI}
}

func (c *FuturesClient) NewPositionsHistory() *futures_positionsHistory {
	return &futures_positionsHistory{callAPI: c.callAPI}
}

func (c *FuturesClient) NewUserTrades() *futures_userTrades {
	return &futures_userTrades{callAPI: c.callAPI}
}

func (c *FuturesClient) NewFundingHistory() *futures_fundingHistory {
	return &futures_fundingHistory{callAPI: c.callAPI}
}

func (c *FuturesClient) NewGetLeverage() *futures_getLeverage {
	return &futures_getLeverage{callAPI: c.callAPI, account: c.accountKey()}
}

func (c *FuturesClient) NewSetLeverage() *futures_setLeverage {
	return &futures_setLeverage{callAPI: c.callAPI, account: c.accountKey()}
}
