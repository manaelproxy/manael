// Copyright (c) 2026 Yamagishi Kazutoshi <ykzts@desire.sh>
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package manael_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/h2non/bimg"
	"manael.org/x/manael/v3"
)

var resizeTests = []struct {
	name            string
	path            string
	accept          string
	wantStatusCode  int
	wantContentType string
	wantWidth       int
	wantHeight      int
}{
	{
		name:            "resize width only",
		path:            "/photo.jpeg?w=400",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
		wantWidth:       400,
		wantHeight:      300,
	},
	{
		name:            "resize height only",
		path:            "/photo.jpeg?h=300",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
		wantWidth:       400,
		wantHeight:      300,
	},
	{
		name:            "resize width and height with fit=cover",
		path:            "/photo.jpeg?w=200&h=200&fit=cover",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
		wantWidth:       200,
		wantHeight:      200,
	},
	{
		name:            "resize width and height with fit=contain",
		path:            "/photo.jpeg?w=200&h=200&fit=contain",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
		wantWidth:       200,
		wantHeight:      150,
	},
	{
		name:            "resize width and height with fit=scale-down",
		path:            "/photo.jpeg?w=200&h=200&fit=scale-down",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
		wantWidth:       200,
		wantHeight:      150,
	},
	{
		name:            "fit=scale-down limited by height keeps the aspect ratio",
		path:            "/photo.jpeg?w=400&h=150&fit=scale-down",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
		wantWidth:       200,
		wantHeight:      150,
	},
	{
		name:            "fit=scale-down with a narrow, tall box does not stretch",
		path:            "/photo.jpeg?w=64&h=4000&fit=scale-down",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
		wantWidth:       64,
		wantHeight:      48,
	},
	{
		name:            "fit=scale-down with a width larger than the image does not enlarge",
		path:            "/photo.jpeg?w=4000&fit=scale-down",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
		wantWidth:       800,
		wantHeight:      600,
	},
	{
		name:            "fit=scale-down with a height larger than the image does not enlarge",
		path:            "/photo.jpeg?h=4000&fit=scale-down",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
		wantWidth:       800,
		wantHeight:      600,
	},
	{
		name:            "fit=scale-down with a box larger than the image does not enlarge",
		path:            "/photo.jpeg?w=16000&h=16000&fit=scale-down",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
		wantWidth:       800,
		wantHeight:      600,
	},
	{
		name:            "fit=scale-down with one side larger than the image scales by the other",
		path:            "/photo.jpeg?w=4000&h=300&fit=scale-down",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
		wantWidth:       400,
		wantHeight:      300,
	},
	{
		name:            "resize PNG image",
		path:            "/logo.png?w=128",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
		wantWidth:       128,
		wantHeight:      128,
	},
	{
		name:           "invalid w parameter (not a number)",
		path:           "/photo.jpeg?w=abc",
		accept:         "image/webp,image/*,*/*;q=0.8",
		wantStatusCode: http.StatusBadRequest,
	},
	{
		name:           "invalid w parameter (zero)",
		path:           "/photo.jpeg?w=0",
		accept:         "image/webp,image/*,*/*;q=0.8",
		wantStatusCode: http.StatusBadRequest,
	},
	{
		name:           "invalid h parameter (negative)",
		path:           "/photo.jpeg?h=-1",
		accept:         "image/webp,image/*,*/*;q=0.8",
		wantStatusCode: http.StatusBadRequest,
	},
	{
		name:           "invalid fit parameter",
		path:           "/photo.jpeg?w=200&fit=stretch",
		accept:         "image/webp,image/*,*/*;q=0.8",
		wantStatusCode: http.StatusBadRequest,
	},
}

// TestNewServeProxy_resize verifies that query-parameter based image resizing
// works correctly and that invalid parameters are rejected with 400 Bad Request.
func TestNewServeProxy_resize(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/photo.jpeg", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/photo.jpeg")
	})
	mux.HandleFunc("/logo.png", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/logo.png")
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}

	p := manael.NewServeProxy(u, manael.WithResizeEnabled(true))

	for _, tc := range resizeTests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "https://manael.test"+tc.path, nil)
			req.Header.Set("Accept", tc.accept)

			w := httptest.NewRecorder()
			p.ServeHTTP(w, req)

			resp := w.Result()
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}

			if got, want := resp.StatusCode, tc.wantStatusCode; got != want {
				t.Errorf("Status Code is %d, want %d", got, want)
			}

			if tc.wantContentType != "" {
				if got, want := resp.Header.Get("Content-Type"), tc.wantContentType; got != want {
					t.Errorf("Content-Type is %s, want %s", got, want)
				}
			}

			if tc.wantWidth > 0 || tc.wantHeight > 0 {
				size, err := bimg.NewImage(body).Size()
				if err != nil {
					t.Fatalf("failed to get image size: %v", err)
				}
				if tc.wantWidth > 0 && size.Width != tc.wantWidth {
					t.Errorf("Width is %d, want %d", size.Width, tc.wantWidth)
				}
				if tc.wantHeight > 0 && size.Height != tc.wantHeight {
					t.Errorf("Height is %d, want %d", size.Height, tc.wantHeight)
				}
			}
		})
	}
}

var resizeLimitsTests = []struct {
	name           string
	path           string
	opts           []manael.ProxyOption
	wantStatusCode int
}{
	{
		name: "width within max limit",
		path: "/photo.jpeg?w=400",
		opts: []manael.ProxyOption{
			manael.WithMaxResizeWidth(4000),
		},
		wantStatusCode: http.StatusOK,
	},
	{
		name: "width exceeds max limit",
		path: "/photo.jpeg?w=5000",
		opts: []manael.ProxyOption{
			manael.WithMaxResizeWidth(4000),
		},
		wantStatusCode: http.StatusBadRequest,
	},
	{
		name: "height within max limit",
		path: "/photo.jpeg?h=300",
		opts: []manael.ProxyOption{
			manael.WithMaxResizeHeight(4000),
		},
		wantStatusCode: http.StatusOK,
	},
	{
		name: "height exceeds max limit",
		path: "/photo.jpeg?h=5000",
		opts: []manael.ProxyOption{
			manael.WithMaxResizeHeight(4000),
		},
		wantStatusCode: http.StatusBadRequest,
	},
	{
		name: "width in allowed widths whitelist",
		path: "/photo.jpeg?w=640",
		opts: []manael.ProxyOption{
			manael.WithAllowedWidths([]int{320, 640, 1280}),
		},
		wantStatusCode: http.StatusOK,
	},
	{
		name: "width not in allowed widths whitelist",
		path: "/photo.jpeg?w=500",
		opts: []manael.ProxyOption{
			manael.WithAllowedWidths([]int{320, 640, 1280}),
		},
		wantStatusCode: http.StatusBadRequest,
	},
	{
		name: "height in allowed heights whitelist",
		path: "/photo.jpeg?h=480",
		opts: []manael.ProxyOption{
			manael.WithAllowedHeights([]int{240, 480, 720}),
		},
		wantStatusCode: http.StatusOK,
	},
	{
		name: "height not in allowed heights whitelist",
		path: "/photo.jpeg?h=360",
		opts: []manael.ProxyOption{
			manael.WithAllowedHeights([]int{240, 480, 720}),
		},
		wantStatusCode: http.StatusBadRequest,
	},
	{
		name:           "no resize params, no limits applied",
		path:           "/photo.jpeg",
		opts:           []manael.ProxyOption{manael.WithMaxResizeWidth(100)},
		wantStatusCode: http.StatusOK,
	},
}

// TestNewServeProxy_resizeLimits verifies that MaxResizeWidth, MaxResizeHeight,
// AllowedWidths, and AllowedHeights configuration options are enforced correctly.
func TestNewServeProxy_resizeLimits(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/photo.jpeg", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/photo.jpeg")
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range resizeLimitsTests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			opts := append([]manael.ProxyOption{manael.WithResizeEnabled(true)}, tc.opts...)
			p := manael.NewServeProxy(u, opts...)

			req := httptest.NewRequest(http.MethodGet, "https://manael.test"+tc.path, nil)
			req.Header.Set("Accept", "image/webp,image/*,*/*;q=0.8")

			w := httptest.NewRecorder()
			p.ServeHTTP(w, req)

			resp := w.Result()
			defer resp.Body.Close()

			if got, want := resp.StatusCode, tc.wantStatusCode; got != want {
				t.Errorf("Status Code is %d, want %d", got, want)
			}
		})
	}
}

// TestNewServeProxy_resizeDisabled verifies that when resize is not enabled
// (the default), resize query parameters are silently ignored and invalid
// resize parameters do not result in a 400 error.
func TestNewServeProxy_resizeDisabled(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/photo.jpeg", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/photo.jpeg")
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}

	// No WithResizeEnabled option — resize is disabled by default.
	p := manael.NewServeProxy(u)

	tests := []struct {
		name string
		path string
	}{
		{name: "w param ignored", path: "/photo.jpeg?w=100"},
		{name: "h param ignored", path: "/photo.jpeg?h=100"},
		{name: "w and h params ignored", path: "/photo.jpeg?w=200&h=200"},
		{name: "invalid w param ignored", path: "/photo.jpeg?w=abc"},
		{name: "negative h param ignored", path: "/photo.jpeg?h=-1"},
		{name: "invalid fit param ignored", path: "/photo.jpeg?w=200&fit=stretch"},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "https://manael.test"+tc.path, nil)
			req.Header.Set("Accept", "image/webp,image/*,*/*;q=0.8")

			w := httptest.NewRecorder()
			p.ServeHTTP(w, req)

			resp := w.Result()
			defer resp.Body.Close()

			// Resize params are ignored, so the request should succeed.
			if got, want := resp.StatusCode, http.StatusOK; got != want {
				t.Errorf("Status Code is %d, want %d (resize params should be ignored when disabled)", got, want)
			}
		})
	}
}

var qualityTests = []struct {
	name            string
	path            string
	accept          string
	opts            []manael.ProxyOption
	wantStatusCode  int
	wantContentType string
}{
	{
		name:            "universal quality via q param",
		path:            "/photo.jpeg?q=80",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
	},
	{
		name:            "webp-specific quality via q param",
		path:            "/photo.jpeg?q=webp:70",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
	},
	{
		name:            "comma-separated format-specific quality",
		path:            "/photo.jpeg?q=webp:70,avif:50",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
	},
	{
		name:            "combined universal and format-specific quality",
		path:            "/photo.jpeg?q=75,webp:65",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
	},
	{
		name:            "multiple q params",
		path:            "/photo.jpeg?q=webp:70&q=80",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
	},
	{
		name:            "out-of-range quality is clamped, not rejected",
		path:            "/photo.jpeg?q=200",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
	},
	{
		name:            "invalid q value falls back to default (no error)",
		path:            "/photo.jpeg?q=notanumber",
		accept:          "image/webp,image/*,*/*;q=0.8",
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
	},
	{
		name:   "WithDefaultQuality proxy option applied",
		path:   "/photo.jpeg",
		accept: "image/webp,image/*,*/*;q=0.8",
		opts: []manael.ProxyOption{
			manael.WithDefaultQuality(75),
		},
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
	},
	{
		name:   "q param overrides WithDefaultQuality",
		path:   "/photo.jpeg?q=65",
		accept: "image/webp,image/*,*/*;q=0.8",
		opts: []manael.ProxyOption{
			manael.WithDefaultQuality(75),
		},
		wantStatusCode:  http.StatusOK,
		wantContentType: "image/webp",
	},
}

func TestNewServeProxy_quality(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/photo.jpeg", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/photo.jpeg")
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range qualityTests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			p := manael.NewServeProxy(u, tc.opts...)

			req := httptest.NewRequest(http.MethodGet, "https://manael.test"+tc.path, nil)
			req.Header.Set("Accept", tc.accept)

			w := httptest.NewRecorder()
			p.ServeHTTP(w, req)

			resp := w.Result()
			defer resp.Body.Close()

			if got, want := resp.StatusCode, tc.wantStatusCode; got != want {
				t.Errorf("Status Code is %d, want %d", got, want)
			}

			if tc.wantContentType != "" {
				if got, want := resp.Header.Get("Content-Type"), tc.wantContentType; got != want {
					t.Errorf("Content-Type is %s, want %s", got, want)
				}
			}
		})
	}
}

// TestNewServeProxy_postProcessor verifies that the PostProcessor hook is
// invoked after conversion and that its output is sent to the client.
func TestNewServeProxy_postProcessor(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/photo.jpeg", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/photo.jpeg")
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("hook is called and output is used", func(t *testing.T) {
		called := false
		sentinel := []byte("processed")

		p := manael.NewServeProxy(u, manael.WithPostProcessor(func(data []byte) ([]byte, error) {
			called = true
			return sentinel, nil
		}))

		req := httptest.NewRequest(http.MethodGet, "https://manael.test/photo.jpeg", nil)
		req.Header.Set("Accept", "image/webp,image/*,*/*;q=0.8")

		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)

		resp := w.Result()
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}

		if !called {
			t.Error("PostProcessor was not called")
		}

		if got, want := resp.StatusCode, http.StatusOK; got != want {
			t.Errorf("Status Code is %d, want %d", got, want)
		}

		if string(body) != string(sentinel) {
			t.Errorf("body = %q, want %q", body, sentinel)
		}

		if got, want := resp.Header.Get("Content-Length"), strconv.Itoa(len(sentinel)); got != want {
			t.Errorf("Content-Length is %s, want %s", got, want)
		}
	})

	t.Run("hook error falls back to original response", func(t *testing.T) {
		p := manael.NewServeProxy(u, manael.WithPostProcessor(func(data []byte) ([]byte, error) {
			return nil, errors.New("post-processor error")
		}))

		req := httptest.NewRequest(http.MethodGet, "https://manael.test/photo.jpeg", nil)
		req.Header.Set("Accept", "image/webp,image/*,*/*;q=0.8")

		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)

		resp := w.Result()
		defer resp.Body.Close()

		if got, want := resp.StatusCode, http.StatusOK; got != want {
			t.Errorf("Status Code is %d, want %d", got, want)
		}

		// On post-processor error, the original (unconverted) content type is served.
		if got := resp.Header.Get("Content-Type"); got != "image/jpeg" {
			t.Errorf("Content-Type is %s, want image/jpeg (fallback to original)", got)
		}
	})

	t.Run("request hook receives inbound request", func(t *testing.T) {
		var gotRequest *http.Request
		sentinel := []byte("request processed")

		p := manael.NewServeProxy(u, manael.WithRequestPostProcessor(func(r *http.Request, data []byte) ([]byte, error) {
			gotRequest = r
			return sentinel, nil
		}))

		req := httptest.NewRequest(http.MethodGet, "https://manael.test/photo.jpeg?cache=key", nil)
		req.Header.Set("Accept", "image/webp,image/*,*/*;q=0.8")

		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)

		if gotRequest == nil {
			t.Fatal("RequestPostProcessor was not called")
		}
		if got, want := gotRequest.URL.Path, req.URL.Path; got != want {
			t.Errorf("request path = %q, want %q", got, want)
		}
		if got, want := gotRequest.URL.RawQuery, req.URL.RawQuery; got != want {
			t.Errorf("request query = %q, want %q", got, want)
		}
		if got, want := w.Body.Bytes(), sentinel; string(got) != string(want) {
			t.Errorf("body = %q, want %q", got, want)
		}
	})

	t.Run("request hook takes precedence over post processor", func(t *testing.T) {
		postProcessorCalled := false
		requestSentinel := []byte("request processed")

		p := manael.NewServeProxy(u,
			manael.WithPostProcessor(func(data []byte) ([]byte, error) {
				postProcessorCalled = true
				return []byte("post processed"), nil
			}),
			manael.WithRequestPostProcessor(func(r *http.Request, data []byte) ([]byte, error) {
				return requestSentinel, nil
			}),
		)

		req := httptest.NewRequest(http.MethodGet, "https://manael.test/photo.jpeg", nil)
		req.Header.Set("Accept", "image/webp,image/*,*/*;q=0.8")

		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)

		if postProcessorCalled {
			t.Error("PostProcessor was called despite RequestPostProcessor being configured")
		}
		if got, want := w.Body.Bytes(), requestSentinel; string(got) != string(want) {
			t.Errorf("body = %q, want %q", got, want)
		}
	})

	t.Run("hook not called when no conversion happens", func(t *testing.T) {
		called := false

		// Use a client that does not accept WebP so no conversion happens.
		p := manael.NewServeProxy(u, manael.WithPostProcessor(func(data []byte) ([]byte, error) {
			called = true
			return data, nil
		}))

		req := httptest.NewRequest(http.MethodGet, "https://manael.test/photo.jpeg", nil)
		// No Accept header → no conversion.

		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)

		resp := w.Result()
		defer resp.Body.Close()

		if called {
			t.Error("PostProcessor should not be called when no conversion occurs")
		}
	})
}

// TestNewServeProxy_responseHeaderProcessor verifies that the response-header
// hook receives the final payload after Manael has set its payload headers.
func TestNewServeProxy_responseHeaderProcessor(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/photo.jpeg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="photo.jpeg"`)
		http.ServeFile(w, r, "testdata/photo.jpeg")
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("can set headers for final payload", func(t *testing.T) {
		final := []byte("final payload")
		called := false
		p := manael.NewServeProxy(u,
			manael.WithPostProcessor(func([]byte) ([]byte, error) { return final, nil }),
			manael.WithResponseHeaderProcessor(func(r *http.Request, header http.Header, data []byte) error {
				called = true
				if got, want := r.URL.Query().Get("cache"), "key"; got != want {
					t.Errorf("request query = %q, want %q", got, want)
				}
				if got, want := string(data), string(final); got != want {
					t.Errorf("data = %q, want %q", got, want)
				}
				if got, want := header.Get("Content-Type"), "image/webp"; got != want {
					t.Errorf("Content-Type = %q, want %q", got, want)
				}
				if got, want := header.Get("Content-Length"), strconv.Itoa(len(final)); got != want {
					t.Errorf("Content-Length = %q, want %q", got, want)
				}
				if got, want := header.Get("Content-Disposition"), `attachment; filename=photo.webp`; got != want {
					t.Errorf("Content-Disposition = %q, want %q", got, want)
				}
				header.Set("ETag", `"final"`)
				return nil
			}),
		)

		req := httptest.NewRequest(http.MethodGet, "https://manael.test/photo.jpeg?cache=key", nil)
		req.Header.Set("Accept", "image/webp")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)

		if !called {
			t.Error("ResponseHeaderProcessor was not called")
		}
		if got, want := w.Body.Bytes(), final; string(got) != string(want) {
			t.Errorf("body = %q, want %q", got, want)
		}
		if got, want := w.Header().Get("ETag"), `"final"`; got != want {
			t.Errorf("ETag = %q, want %q", got, want)
		}
		if got, want := w.Header().Get("Content-Length"), strconv.Itoa(len(final)); got != want {
			t.Errorf("Content-Length = %q, want %q", got, want)
		}
	})

	t.Run("hook error falls back to original response", func(t *testing.T) {
		p := manael.NewServeProxy(u, manael.WithResponseHeaderProcessor(func(_ *http.Request, header http.Header, _ []byte) error {
			header.Set("ETag", `"should-not-be-sent"`)
			return errors.New("response-header processor error")
		}))

		req := httptest.NewRequest(http.MethodGet, "https://manael.test/photo.jpeg", nil)
		req.Header.Set("Accept", "image/webp")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)

		resp := w.Result()
		defer resp.Body.Close()
		if got, want := resp.Header.Get("Content-Type"), "image/jpeg"; got != want {
			t.Errorf("Content-Type = %q, want %q", got, want)
		}
		if got := resp.Header.Get("ETag"); got != "" {
			t.Errorf("ETag = %q, want empty", got)
		}
	})
}

// responseSignal passes requests on to next, and closes received once a
// response's headers have come back.
type responseSignal struct {
	next     http.RoundTripper
	received chan struct{}
	once     sync.Once
}

func (s *responseSignal) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := s.next.RoundTrip(r)
	if err == nil {
		s.once.Do(func() { close(s.received) })
	}
	return res, err
}

// TestNewServeProxy_logger verifies that a conversion that fails is logged at
// ERROR through the logger given with WithLogger, unless the request it serves
// had already ended, which is the client's doing and is logged at DEBUG.
func TestNewServeProxy_logger(t *testing.T) {
	photo, err := os.ReadFile("testdata/photo.jpeg")
	if err != nil {
		t.Fatal(err)
	}

	// /stalled.jpeg writes the start of the photo and then waits for the proxy
	// to hang up, so the conversion is still reading the body when the request
	// is canceled.
	mux := http.NewServeMux()
	mux.HandleFunc("/stalled.jpeg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Content-Length", strconv.Itoa(len(photo)))
		_, _ = w.Write(photo[:len(photo)/2])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("/broken.jpeg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("not a JPEG"))
	})
	mux.HandleFunc("/photo.jpeg", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/photo.jpeg")
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}

	newLogger := func() (*slog.Logger, *bytes.Buffer) {
		var buf bytes.Buffer
		return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
	}

	t.Run("request canceled while the origin body is read", func(t *testing.T) {
		logger, buf := newLogger()
		p := manael.NewServeProxy(u, manael.WithLogger(logger))

		// The proxy fetches the upstream through http.DefaultTransport. The
		// request is canceled once the upstream response has reached the
		// proxy, so that what fails is the read of the body the conversion is
		// waiting for, not the fetch.
		signal := &responseSignal{next: http.DefaultTransport, received: make(chan struct{})}
		http.DefaultTransport = signal
		t.Cleanup(func() { http.DefaultTransport = signal.next })

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "https://manael.test/stalled.jpeg", nil)
		req.Header.Set("Accept", "image/webp")

		go func() {
			<-signal.received
			cancel()
		}()
		p.ServeHTTP(httptest.NewRecorder(), req)

		if got := buf.String(); strings.Contains(got, "level=ERROR") {
			t.Errorf("logged at ERROR:\n%s", got)
		}
		if got := buf.String(); !strings.Contains(got, `level=DEBUG msg="failed to convert image"`) {
			t.Errorf("conversion failure not logged at DEBUG:\n%s", got)
		}
	})

	t.Run("post-processor fails after the request ended", func(t *testing.T) {
		logger, buf := newLogger()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		p := manael.NewServeProxy(u,
			manael.WithLogger(logger),
			manael.WithRequestPostProcessor(func(r *http.Request, _ []byte) ([]byte, error) {
				cancel()
				return nil, r.Context().Err()
			}),
		)

		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "https://manael.test/photo.jpeg", nil)
		req.Header.Set("Accept", "image/webp")
		p.ServeHTTP(httptest.NewRecorder(), req)

		if got := buf.String(); strings.Contains(got, "level=ERROR") {
			t.Errorf("logged at ERROR:\n%s", got)
		}
		if got := buf.String(); !strings.Contains(got, `level=DEBUG msg="post-processor failed"`) {
			t.Errorf("post-processor failure not logged at DEBUG:\n%s", got)
		}
	})

	t.Run("conversion fails on a request still waiting", func(t *testing.T) {
		logger, buf := newLogger()
		p := manael.NewServeProxy(u, manael.WithLogger(logger))

		req := httptest.NewRequest(http.MethodGet, "https://manael.test/broken.jpeg", nil)
		req.Header.Set("Accept", "image/webp")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)

		if got, want := w.Header().Get("Content-Type"), "image/jpeg"; got != want {
			t.Errorf("Content-Type = %q, want %q", got, want)
		}
		if got := buf.String(); !strings.Contains(got, `level=ERROR msg="failed to convert image"`) {
			t.Errorf("conversion failure not logged at ERROR:\n%s", got)
		}
	})
}
