//
// Created by HuyN on 2026/10/17.
// Description: HTTP Client chuyên trách giao tiếp với AI Server bên ngoài, đóng gói dữ liệu nhị phân/multipart
// và nhận phản hồi phân tích chẩn đoán bệnh cây trồng.
//

package upstream

import (
	"net"
	"net/http"
	"strings"
	"time"
)

type AIClient struct {
	baseURL    string
	httpClient *http.Client
}

func NewAIClient(baseURL string) *AIClient {
	return &AIClient{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
			Transport: &http.Transport{
				MaxIdleConns:    500,
				MaxConnsPerHost: 200,
				IdleConnTimeout: 90 * time.Second,
				DialContext: (&net.Dialer{
					Timeout:   2 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
			},
		},
	}
}

func (c *AIClient) ForwardImageStream(upload *http.Request, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(upload.Context(), http.MethodPost, strings.TrimRight(c.baseURL, "/")+"/v1/predict/image", upload.Body)
	if err != nil {
		return nil, err
	}

	contentType := upload.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	req.ContentLength = upload.ContentLength
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("ngrok-skip-browser-warning", "true")
	return c.httpClient.Do(req)
}
