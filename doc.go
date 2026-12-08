// Package runa provides the micro-kernel for the Runa modular Go web framework.
//
// The root module owns application startup, typed dependency injection, config,
// commands, business modules, lifecycle, host units, errors, and application
// time. Transports (route, ws, jsonrpc), capabilities (cache, queue, database,
// storage, auth, openapi, observe), and heavy drivers are installed on demand
// as independent Go modules.
package runa
