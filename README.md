<div align="center">

# fun

**A minimal, strongly-typed, single-endpoint Go RPC framework built on fasthttp**

No routing boilerplate · No URL stitching · No hand-written clients · Lossless `int64` end-to-end

[![Go Version](https://img.shields.io/badge/Go-1.27%2B-00ADD8?style=flat-square&logo=go)](https://go.dev/)
[![Go Reference](https://pkg.go.dev/badge/github.com/chiyilab/fun.svg)](https://pkg.go.dev/github.com/chiyilab/fun)
[![Release](https://img.shields.io/github/v/release/chiyilab/fun?style=flat-square)](https://github.com/chiyilab/fun/releases)

**English** · [简体中文](docs/README.zh.md)

[Quick Start](#quick-start) · [Core Features](#core-features) · [Full Manual (中文)](docs/README.zh.md) · [fun-cli](https://github.com/chiyilab/fun-cli)

</div>

---

## Why fun?

Traditional REST APIs require maintaining routes on the server, keeping docs in sync, and hand-writing request wrappers and types on the client. `fun` routes every business call through a single `POST /cell` endpoint, dispatching by `serviceName.methodName` via reflection:

```mermaid
flowchart LR
    A["Go Service Definition<br/>Struct + Methods + DTOs"] -->|"BindService"| B["fun Server<br/>POST /cell · Guard · DI · NDJSON"]
    A -->|"GenCode / fun gen"| C["Generated Typed Clients<br/>TypeScript & Go"]
    C -->|"Type-safe RPC & Lossless JSON"| B
```

### 1. Declare Your Service & DTOs Once in Go

```go
type OrderSvc struct{ fun.Ctx }

func (s *OrderSvc) Create(dto CreateOrderDto) (OrderDto, error) {
	return OrderDto{
		Id:     snowflake.Next(), // int64 snowflake ID, lossless end-to-end
		Amount: "199.00",         // use string for exact decimals / currency
	}, nil
}
```

### 2. Call from the Auto-Generated TypeScript Client

```ts
const api = funApi.create("/api");
const res = await api.orderSvc.create({ sku: "x", count: 2 });

if (res.status === 0) {
	// Integers > 2^53 are automatically parsed as BigInt — zero precision loss
	console.log(res.data.id);
}
```

---

## Core Features

| Feature | Description |
|---|---|
| **Single-Endpoint RPC** | All RPC calls go through `POST /cell`. Methods use one of three signatures: `error`, `(T, error)`, or `(*fun.Stream[T], error)`. |
| **Type-as-Protocol** | DTOs are Go `struct`s validated recursively at registration time. Ambiguous types (`int`, `float`, `map`, `any`) panic at startup rather than failing in production. |
| **Lossless `int64`** | The server decodes DTOs directly from raw JSON bytes (`encoding/json/v2`), and the TS client parses integers exceeding `2^53` into native `BigInt`. |
| **Lightweight DI** | `fun.Wired[T]()` manages singletons, service/guard pointer fields are auto-wired, and internal `Box` dependencies use `` `fun:"auto"` `` with optional `New()` hooks. |
| **Guard Interceptors** | Global and per-service Guard chains run before method execution, short-circuiting on `error` into a unified `Result` envelope (`fun.Error(code, msg)`). |
| **NDJSON Streaming** | Return `*fun.Stream[T]` for line-delimited JSON streaming with 25s server heartbeats; the TS client supports exponential-backoff reconnects and idle watchdogs. |
| **Custom Routes & CORS** | `BindRoute` handles exact and wildcard paths (`/prefix/*`) for health checks, webhooks, and uploads; `CORS` enforces origin allowlists. |
| **Dual Client Codegen** | `GenCode` emits idiomatic TypeScript and Go clients (types, enums, interceptors, error normalization). `BindServiceForGen` runs without DB/Redis connections. |
| **Production Ready** | Graceful `Shutdown`, configurable body/concurrency/timeout limits, plus [fun-cli](https://github.com/chiyilab/fun-cli) for scaffolding, hot reload, and live API docs. |

---

## Installation

Requires **Go 1.27** or higher:

```bash
go get github.com/chiyilab/fun@latest
```

> [!TIP]
> Scaffold a ready-to-run project in seconds with [fun-cli](https://github.com/chiyilab/fun-cli):
> ```bash
> go install github.com/chiyilab/fun-cli/cmd/fun@latest
> fun new myapp && cd myapp && go mod tidy && go run .
> ```

---

## Quick Start

### Step 1: Write and Start the Server

```go
package main

import "github.com/chiyilab/fun"

type HelloDto struct {
	Name string
}

type GreetSvc struct{ fun.Ctx }

func (s *GreetSvc) Hello(dto HelloDto) (string, error) {
	return "hello " + dto.Name, nil
}

func main() {
	f := fun.GetFun()
	if err := f.BindService(&GreetSvc{}); err != nil {
		panic(err)
	}
	f.Start(8080) // blocks; use `go f.Start(...)` + `f.Shutdown(ctx)` for graceful shutdown
}
```

### Step 2: Test the RPC Endpoint

```bash
curl -X POST http://localhost:8080/cell \
  -H 'Content-Type: application/json' \
  -d '{"serviceName":"greetSvc","methodName":"hello","data":{"name":"world"}}'
# {"data":"hello world","status":0}
```

### Step 3: Generate the TypeScript Client

For daily development, `fun gen ts` scans your project automatically. You can also invoke the generator directly in Go:

```go
// BindServiceForGen collects metadata only — no database or Redis required
f := fun.New()
f.BindServiceForGen(&GreetSvc{})

fun.SetOutput("./frontend/src/api")
fun.GenCode(fun.GenTs{}) // outputs to ./frontend/src/api/ts/
```

Call from TypeScript:

```ts
import api from "./api/ts/fun";

const client = api.create("/api");
const res = await client.greetSvc.hello({ name: "world" });
if (res.status === 0) {
	console.log(res.data); // "hello world"
}
```

---

## Documentation

The comprehensive reference manual is available in Chinese at **[docs/README.zh.md](docs/README.zh.md)**:

| Topic | Highlights |
|---|---|
| [Services & DTOs](docs/README.zh.md#2-服务定义与方法签名) | Method signatures, allowed/disallowed types, required vs. nullable fields, enums |
| [Context & DI](docs/README.zh.md#5-请求上下文-ctx) | `fun.Ctx`, real client IP resolution, `Wired[T]`, `New()` lifecycle |
| [Guards & Errors](docs/README.zh.md#7-guard-鉴权) | Global/service Guards, `Result` status codes, wire protocol & precision |
| [Streaming & Routes](docs/README.zh.md#10-流式响应ndjson) | `*fun.Stream[T]` heartbeats & cleanup, `BindRoute` wildcards, multipart uploads |
| [TS & Go Clients](docs/README.zh.md#15-typescript-客户端) | Interceptors, `AbortSignal`, stream reconnect watchdog, `StreamWithContext` |
| [CLI, Deploy & FAQ](docs/README.zh.md#17-fun-cli-工具链) | `fun-cli` commands, Vite/Nginx reverse proxy setup, troubleshooting |

---

## Ecosystem & Community

- **Companion CLI**: [github.com/chiyilab/fun-cli](https://github.com/chiyilab/fun-cli) (`fun new` / `fun gen` / `fun run` / `fun docs`)
- **Support QQ**: `1114639355`
- **QQ Group**: `605067997`
- **Email**: `1114639355@qq.com`
