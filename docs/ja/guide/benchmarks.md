# ベンチマーク & パフォーマンス

ここでは、WAF・デフォルトブロックルール・AI/不審トラフィック検出を有効にした状態で、プレーンな TLS リバースプロキシと比較してどれだけのオーバーヘッドが生じるかを計測しています。

## テスト環境と計測方法

すべての計測は同一マシン・同一条件で実施し、**同一の ECDSA P-256 証明書**で TLS 1.3 を終端し、`1 KiB`（`1024` バイト）のボディを返す**同一の Go HTTP/1.1 アップストリームサーバー**へプロキシしました。

| 項目 | 値 |
| :--- | :--- |
| **ハードウェア** | Apple M4 (10 コア CPU, 16 GiB RAM) |
| **OS / ランタイム** | macOS 26.6.1 (`darwin/arm64`), Go `1.27.5` |
| **比較対象プロキシ** | **Gymbag** `v0.3.0`、**Caddy** `v2.11.9`、**Nginx** `1.31.8` |
| **同時実行数** | `64` 並列ワーカー（HTTP/2 は `8` 本の多重化 TCP 接続） |
| **計測時間** | 各シナリオ `2s` ウォームアップ + `8s` 本計測（1 サーバーずつ単独起動） |
| **アップストリーム調整** | 3 製品ともアイドルアップストリーム keep-alive を `1024` に設定し、アクセスログを無効化（Nginx は `access_log off`、Caddy は `level ERROR`） |
| **アップストリーム直結基準** | `151,909 req/s`（平文 HTTP/1.1、`0.330 ms` p50、`1.954 ms` p99、`0` エラー） |

各シナリオを 1 回実行し、計測開始から 6 秒後に RSS を記録しました。`verify 0` では、サーバーのテスト用秘密鍵で署名した有効な `waf_clearance` Cookie を送信しました。

## HTTPS リバースプロキシ比較（HTTP/1.1 Keep-Alive）

一般的なブラウザヘッダー（`User-Agent`、`Accept`、`Accept-Language`、`Sec-Fetch-Mode`）を付与した 64 本の持続的 TLS 1.3 接続での計測結果です。

| サーバー＆モード | スループット (RPS) | 平均レイテンシ | p50 | p95 | p99 | RSS メモリ | エラー |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **78,220** | 0.817 ms | 0.422 ms | 2.634 ms | 7.252 ms | 47.7 MiB | 0 |
| **Gymbag `v0.3.0`** (`protect off`, 純プロキシ) | **72,694** | 0.880 ms | 0.759 ms | 1.823 ms | 3.004 ms | 60.5 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 3`, フル WAF 有効) | **60,271** | 1.061 ms | 0.869 ms | 2.341 ms | 4.261 ms | 58.3 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 0`, Cookie 認証済) | **58,656** | 1.090 ms | 0.869 ms | 2.492 ms | 4.608 ms | 55.9 MiB | 0 |
| **Caddy `v2.11.9`** (Go, keep-alive 調整済) | **51,433** | 1.244 ms | 0.909 ms | 3.435 ms | 5.773 ms | 71.9 MiB | 0 |

## HTTPS リバースプロキシ比較（HTTP/2）

8 本の HTTP/2 TLS 1.3 接続上で 64 ワーカーを多重化した計測結果です。

| サーバー＆モード | スループット (RPS) | 平均レイテンシ | p50 | p95 | p99 | RSS メモリ | エラー |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **98,825** | 0.647 ms | 0.469 ms | 1.494 ms | 3.356 ms | 46.3 MiB | 0 |
| **Gymbag `v0.3.0`** (`protect off`, 純プロキシ) | **58,544** | 1.092 ms | 0.844 ms | 2.459 ms | 5.312 ms | 55.8 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 0`, Cookie 認証済) | **55,392** | 1.155 ms | 0.909 ms | 2.643 ms | 5.474 ms | 56.7 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 3`, フル WAF 有効) | **51,299** | 1.246 ms | 0.912 ms | 2.858 ms | 6.689 ms | 53.0 MiB | 0 |
| **Caddy `v2.11.9`** (Go, keep-alive 調整済) | **37,648** | 1.699 ms | 1.330 ms | 4.002 ms | 6.928 ms | 67.3 MiB | 0 |

## エッジ WAF ブロック性能（`/.env` プローブ）

アップストリームにトラフィックを流さず Gymbag のエッジでプローブを拒否（`403 Forbidden`）した際の結果です。

| シナリオ | スループット (RPS) | 平均レイテンシ | p50 | p95 | p99 | 帯域幅 | エラー |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Gymbag エッジブロック (`/.env`, HTTPS / HTTP/1.1)** | **112,761** | 0.567 ms | 0.403 ms | 1.537 ms | 3.384 ms | 295.2 MiB/s | 0 |

## バイナリサイズとメモリ使用量

| サーバー | 実行ファイルサイズ | 外部ランタイム依存 | 定常時 RSS（負荷時） |
| :--- | ---: | :--- | ---: |
| **Gymbag `v0.3.0`** | **14.9 MB**（UI・アセット埋め込み済み静的バイナリ） | なし (`CGO_ENABLED=0`) | 53.0–60.5 MiB |
| **Caddy `v2.11.9`** | 49.0 MB | なし | 67.3–71.9 MiB |
| **Nginx `1.31.8`** | 1.5 MB | OpenSSL 4, PCRE2, libc | 46.3–47.7 MiB（master + 10 workers） |

## まとめ

今回の測定では、`verify 3` のスループットは HTTP/1.1 で **60,271 req/s**、HTTP/2 で **51,299 req/s** となり、`protect off` と比べてそれぞれ 17%、12% 低下しました。`/.env` へのリクエストは **112,761 req/s**（p50 は 0.403 ms）で拒否され、上流には 1 件も届きませんでした。

## WAF マイクロベンチマーク（`go test -bench`）

ローカル環境で WAF エンジンのベンチマークを実行するには次のようにします。

```bash
go test -bench=BenchmarkEngineDecideHTTP -benchmem ./internal/waf
```

Apple M4（`darwin/arm64`、Go `1.27.5`）での計測結果:

| ベンチマーク | 時間 / リクエスト | バイト / Op | アロケーション / Op |
| :--- | ---: | ---: | ---: |
| `ProtectOff`（形式チェック + ACME バイパス） | **144.1 ns/op** | 288 B/op | 1 alloc/op |
| `Verify3_BlockDotEnv`（デフォルトブロックルール一致） | **191.2 ns/op** | 336 B/op | 2 allocs/op |
| `Verify0_ClearedCookie`（キャッシュ済み HMAC クリアランス） | **1,104 ns/op** | 368 B/op | 3 allocs/op |
| `Verify3_BrowserPassThrough`（全検査 + DFA） | **1,837 ns/op** | 368 B/op | 3 allocs/op |

## ホットパスを小さく保つ工夫

- **シングルパス HTTPS ハンドラ**: `r.WithContext` による複製や中間マップの割り当てを行わず、リクエストごとに 1 パスでルート・クライアント IP・HSTS・WebSocket アップグレード状態を解決します。
- **ASCII Aho-Corasick DFA**: 組み込みの AI ボット署名、不審なクライアントトークン、クエリ攻撃パターン、カスタム `user_agent` ルールを大文字小文字を区別しない DFA にコンパイルします（`O(len(input))`、リクエストごとの小文字変換なし）。
- **完全一致マップと単純グロブ判定**: 完全一致パスや単純なグロブ（`prefix*`、`*suffix`、`*sub*`）では正規表現評価をスキップし、`%` や `+` がなければクエリのアンエスケープも行いません。
- **64 シャード化レート制限＆クリアランスキャッシュ**: レートカウンタと認証済み `(token, host, IP)` キャッシュ参照におけるコア間のロック競合を回避します。
- **事前パース済みアップストリームとバッファプール**: 設定読み込み時にアップストリーム URL をパースし、`32 KiB` のプロキシコピーバッファを `sync.Pool` で再利用します。トランスポートはホストあたり `1024` 本のアイドル接続をプールし（`DisableCompression: true`）、ストリーミングのフラッシュは SSE または `Content-Length` 不明時のみ行います。
- **事前レンダリング応答とアトミック SNI**: チャレンジ HTML テンプレート、拒否ページ、アセット ETag、SNI 証明書マップを `atomic.Pointer` で差し替えます。

## ベンチマークで使用したリファレンス設定

::: code-group
```caddyfile [Gymbag (verify 3)]
{
    bind 127.0.0.1
    admin off
    http_port 19081
    https_port 19446
    tls bench-cert.pem bench-key.pem
    auto_hosts off
    ip_security off
    ip_reputation off
    ai_ip_list off
}

localhost {
    reverse_proxy http://127.0.0.1:19080
    verify 3
    rate_limit 100000000 60
    verify_timeout 24h
}
```

```caddyfile [Caddy v2.11.9]
{
    admin off
    auto_https off
    log {
        level ERROR
    }
}

https://localhost:19444 {
    bind 127.0.0.1
    tls bench-cert.pem bench-key.pem
    reverse_proxy 127.0.0.1:19080 {
        transport http {
            keepalive_idle_conns 4096
            keepalive_idle_conns_per_host 1024
        }
    }
}
```

```nginx [Nginx 1.31.8]
worker_processes auto;
events { worker_connections 4096; }

http {
    access_log off;
    sendfile on;
    tcp_nopush on;
    tcp_nodelay on;
    keepalive_requests 100000;

    upstream backend {
        server 127.0.0.1:19080;
        keepalive 1024;
    }

    server {
        listen 127.0.0.1:19443 ssl;
        http2 on;
        server_name localhost;
        ssl_certificate     bench-cert.pem;
        ssl_certificate_key bench-key.pem;
        ssl_protocols       TLSv1.2 TLSv1.3;
        ssl_session_cache   shared:SSL:10m;

        location / {
            proxy_pass http://backend;
            proxy_http_version 1.1;
            proxy_set_header Connection "";
            proxy_set_header Host $host;
            proxy_set_header X-Forwarded-For $remote_addr;
            proxy_set_header X-Real-IP $remote_addr;
            proxy_set_header X-Forwarded-Proto https;
        }
    }
}
```
:::
