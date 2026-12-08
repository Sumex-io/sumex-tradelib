package kucoin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

type aPIError struct {
	Code     string `json:"code"`
	Message  string `json:"msg"`
	Response []byte `json:"-"`
}

func (e aPIError) Error() string {
	return string(e.Response)
}

func (e aPIError) IsValid() bool {
	return e.Message == "" && e.Code == "200000"
}

// ===============SPOT=================
func (c *SpotClient) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error) {
	if c.Proxy != "" {
		r.Proxy = c.Proxy
	}

	r.BaseURL = c.BaseURL
	r.TimeOffset = c.TimeOffset
	opts = append(opts, createFullURL, createBody, createSign, createHeaders, partnerHeaders(c.BrokerName, c.BrokerID, c.apiKey), createReq)
	req, err := r.Build(ctx, c.apiKey, c.secretKey, c.memo, opts...)
	if err != nil {
		return []byte{}, &http.Header{}, err
	}

	c.debug("FullURL %s\n", r.FullURL)
	c.debug("Body %s\n", r.BodyString)
	c.debug("Sign %s\n", r.Sign)
	c.debug("Headers %+v\n", r.Header)
	c.debug("request: %#v\n", req)

	res, err := r.DoFunc(req)
	if err != nil {
		return []byte{}, &http.Header{}, err
	}
	data, err = r.ReadAllBody(res.Body, res.Header.Get("Content-Encoding"))
	if err != nil {
		return []byte{}, &http.Header{}, err
	}
	defer func() {
		cerr := res.Body.Close()

		if err == nil && cerr != nil {
			err = cerr
		}
	}()

	c.debug("response: %#v\n", res)
	c.debug("response body: %s\n", string(data))
	c.debug("response status code: %d\n", res.StatusCode)

	apiErr := new(aPIError)
	e := json.Unmarshal(data, apiErr)
	if e != nil {
		c.debug("failed to unmarshal json: %s\n", e)
	}
	if !apiErr.IsValid() {
		c.debug("Answer Not Walid: %+v\n", apiErr)
		apiErr.Response = data
		return nil, &res.Header, apiErr
	}
	return data, &res.Header, nil
}

// ===============FUTURES=================

func (c *FuturesClient) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error) {
	if c.Proxy != "" {
		r.Proxy = c.Proxy
	}
	r.BaseURL = c.BaseURL
	r.TimeOffset = c.TimeOffset

	if r.Endpoint == "/api/v1/user/api-key" || r.Endpoint == "/api/v3/position/update-user-leverage" || r.Endpoint == "/api/ua/v1/unified/account/modify-leverage" {
		r.BaseURL = "https://api.kucoin.com"
	}

	opts = append(opts, createFullURL, createBody, createSign, createHeaders, partnerHeaders(c.BrokerName, c.BrokerID, c.apiKey), createReq)
	req, err := r.Build(ctx, c.apiKey, c.secretKey, c.memo, opts...)
	if err != nil {
		return []byte{}, &http.Header{}, err
	}

	c.debug("FullURL %s\n", r.FullURL)
	c.debug("Body %s\n", r.BodyString)
	c.debug("Sign %s\n", r.Sign)
	c.debug("Headers %+v\n", r.Header)
	c.debug("request: %#v\n", req)

	res, err := r.DoFunc(req)
	if err != nil {
		return []byte{}, &http.Header{}, err
	}
	data, err = r.ReadAllBody(res.Body, res.Header.Get("Content-Encoding"))
	if err != nil {
		return []byte{}, &http.Header{}, err
	}
	defer func() {
		cerr := res.Body.Close()

		if err == nil && cerr != nil {
			err = cerr
		}
	}()

	c.debug("response: %#v\n", res)
	c.debug("response body: %s\n", string(data))
	c.debug("response status code: %d\n", res.StatusCode)

	apiErr := new(aPIError)
	e := json.Unmarshal(data, apiErr)
	if e != nil {
		c.debug("failed to unmarshal json: %s\n", e)
	}
	if !apiErr.IsValid() {
		c.debug("Answer Not Walid: %+v\n", apiErr)
		apiErr.Response = data
		return nil, &res.Header, apiErr
	}
	return data, &res.Header, nil
}

// =============END================
func createFullURL(r *utils.Request) error {
	fullURL := fmt.Sprintf("%s%s", r.BaseURL, r.Endpoint)
	queryString := r.Query.Encode()
	if queryString != "" {
		fullURL = fmt.Sprintf("%s?%s", fullURL, queryString)
	}
	r.QueryString = queryString
	r.FullURL = fullURL
	return nil
}

func createBody(r *utils.Request) error {
	body := &bytes.Buffer{}
	j, err := json.Marshal(r.Form)
	if err != nil {
		return err
	}
	bodyString := string(j)
	if bodyString == "{}" {
		bodyString = ""
	} else {

		if r.Form.Get("is_batch") != "" {
			bodyString = r.Form.Get("is_batch")
		} else {
			bodyString = strings.Replace(bodyString, "[\"", "\"", -1)
			bodyString = strings.Replace(bodyString, "\"]", "\"", -1)

			if r.Form.Get("attachAlgoOrds") != "" {
				bodyString = strings.Replace(bodyString, "\"[", "[", -1)
				bodyString = strings.Replace(bodyString, "]\"", "]", -1)
				bodyString = strings.Replace(bodyString, `\"`, `"`, -1)
			}
		}
	}

	if bodyString != "" {
		body = bytes.NewBufferString(bodyString)
	}
	r.BodyString = bodyString
	r.Body = body
	return nil
}

func createSign(r *utils.Request) error {
	if r.SecType == utils.SecTypeSigned {
		r.Timestamp = utils.CurrentTimestamp() - r.TimeOffset

		sf, err := utils.SignFunc(utils.KeyTypeHmacBase64)
		if err != nil {
			return err
		}
		path := r.Endpoint
		if r.QueryString != "" {
			path = fmt.Sprintf("%s?%s", path, r.QueryString)
		}
		raw := fmt.Sprintf("%d%s%s%s", r.Timestamp, r.Method, path, r.BodyString)
		sign, err := sf(r.TmpSig, raw)
		if err != nil {
			return err
		}
		r.TmpSig = ""
		r.Sign = *sign
	}
	return nil
}

func createHeaders(r *utils.Request) error {
	header := http.Header{}
	if r.Header != nil {
		header = r.Header.Clone()
	}

	header.Set("Content-Type", "application/json")
	if r.SecType == utils.SecTypeSigned {
		header.Set("KC-API-KEY", r.TmpApi)
		header.Set("KC-API-PASSPHRASE", r.TmpMemo)
		header.Set("KC-API-SIGN", r.Sign)
		header.Set("KC-API-TIMESTAMP", fmt.Sprintf("%d", r.Timestamp))
		// header.Set("KC-API-KEY-VERSION", r.Sign)

	}
	r.TmpApi = ""
	r.TmpMemo = ""
	r.Header = header
	return nil
}

func createReq(r *utils.Request) error {
	return nil
}

// partnerHeaders signs the broker headers over the request's own timestamp, so a renewed request carries fresh ones.
func partnerHeaders(brokerName, brokerID, apiKey string) utils.RequestOption {
	return func(r *utils.Request) error {
		if brokerID == "" {
			return nil
		}
		sf, err := utils.SignFunc(utils.KeyTypeHmacBase64)
		if err != nil {
			return nil
		}
		sign, err := sf(brokerID, fmt.Sprintf("%d%s%s", r.Timestamp, brokerName, apiKey))
		if err != nil {
			return nil
		}
		header := http.Header{}
		if r.Header != nil {
			header = r.Header.Clone()
		}
		header.Set("KC-BROKER-NAME", brokerName)
		header.Set("KC-API-PARTNER", brokerName)
		header.Set("KC-API-PARTNER-SIGN", *sign)
		header.Set("KC-API-PARTNER-VERIFY", "True")
		r.Header = header
		return nil
	}
}
