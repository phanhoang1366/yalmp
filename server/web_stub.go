//go:build !dashboard

package main

import "net/http"

func assets() http.Handler { return http.NotFoundHandler() }
