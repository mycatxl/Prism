[日本語](README_ja.md) · [English](README.md) · [简体中文](README_zh.md)

<div align="center">
  <img src="internal/api/web/public/prism-mark.svg" alt="Prism ロゴ" width="96">
  <h1>Prism</h1>
  <p><strong>単一ポートのプロキシルーティング · マルチテナント管理</strong></p>
  <p>上流ノード、固定ルーティング、認証付きプロキシ接続、運用機能を一つのサービスに。</p>
  <p>
    <a href="https://github.com/mycatxl/Prism/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/mycatxl/Prism/ci.yml?branch=main&label=CI"></a>
    <a href="https://github.com/mycatxl/Prism/blob/main/LICENSE"><img alt="ライセンス：GPL-3.0" src="https://img.shields.io/badge/license-GPL--3.0-blue.svg"></a>
    <img alt="Go 1.27" src="https://img.shields.io/badge/Go-1.27-00ADD8?logo=go">
  </p>
  <p><a href="#クイックスタート">クイックスタート</a> · <a href="#プロキシ接続">プロキシ接続</a> · <a href="#ドキュメント">ドキュメント</a></p>
</div>

**対象バージョン：v0.6.0** · コンテナイメージ：`ghcr.io/mycatxl/prism:0.6.0`

Prism は、単一ポートで HTTP/HTTPS プロキシ、SOCKS5、リバースプロキシを提供するマルチテナント対応サービスです。管理者向けの制御プレーンと、テナント向けのセルフサービス Web コンソールを内蔵しています。

## 主な機能

- **マルチテナント管理：** ユーザー、プラン、サブスクリプション、キーを管理し、テナントごとにデータを分離します。
- **AccessKey 認証：** プロキシキーごとにプラットフォーム、送信元 IP、有効期限を制限できます。完全なキーは発行時に一度だけ表示され、保存時は pepper で保護した検証ハッシュを使用します。
- **固定ルーティング：** プラットフォーム、ユーザー、アカウント単位でリースを分離します。障害切替時に出口 IP を維持でき、手動ローテーションにも対応します。
- **根拠に基づくノード評価：** 現在の出口 IPv4 に対する有効な IPPure 評価を使用します。未評価、失敗、期限切れのスコアは有効な測定値と区別します。
- **管理 WebUI：** 管理者とテナントの画面を分離し、英語・簡体字中国語の UI を提供します。
- **オフライン管理者復旧：** サービス停止後に `recover-admin` で管理者を再作成し、既存のアカウント、二要素認証、契約、使用量を保持します。

## クイックスタート

### ローカルビルド

必要なもの：Go **1.27.5 以上**、Node.js **22.12.0 以上**、npm、make。ビルド時に Web コンソールを生成し、Go バイナリに埋め込みます。

```bash
make build VERSION=v0.6.0
./bin/prism init --admin-username admin
./bin/prism run
```

`http://127.0.0.1:2260/ui/` を開きます。初期化で最初の管理者、データベース、キー pepper、プライベートな `.env` を作成します。生成された管理者パスワードはローカル端末に一度だけ表示されるため、安全に保存してください。登録機能は既定で無効です。`init` は新規インストール専用で、ユーザーが存在するデータベースでは拒否されます。

### Docker Compose

Docker と Compose が必要です。新規デプロイでは、サンプルをコピーし、ホスト側に権限を制限した `.env` を作成します。

```bash
cp docker-compose.yml.example docker-compose.yml
(umask 077; set -C; printf 'PRISM_PROXY_TOKEN=%s\n' "$(openssl rand -hex 32)" > .env)
```

イメージはソースからビルドするか、公開後に `ghcr.io/mycatxl/prism:0.6.0` を利用できます。共有状態ボリュームを一度だけ初期化してから起動します。

```bash
docker compose run --rm prism prism init --dir /tmp --admin-username admin
docker compose up -d
```

WebUI は `http://127.0.0.1:2260/ui/` です。サンプルはホスト側ポートをループバックにのみ公開し、状態、キャッシュ、ログを名前付きボリュームに保存します。`.env` と生成された管理者パスワードは公開しないでください。

## プロキシ接続

既定のリスナーは、HTTP フォワードプロキシ、CONNECT による HTTPS、認証付き SOCKS5 TCP CONNECT、HTTP/HTTPS リバース転送、API、`/ui/` を同一ポートで提供します。

| 接続方式 | クライアント設定 |
| --- | --- |
| HTTP プロキシ / CONNECT | Basic 認証：ユーザー名 `Platform.Account`、パスワードは完全な proxy AccessKey |
| SOCKS5 | ユーザー名 `Platform.Account`、パスワードは完全な proxy AccessKey |
| リバースプロキシ | Prism リスナー上の `/<ACCESS_KEY>/Platform.Account/https/example.com/path` |

`Platform` は利用権限のあるルーティング先、`Account` はテナント内の固定リースを識別します。実際の利用にはキーの有効状態、期限、プラットフォーム権限、IP 許可リスト、利用枠が適用されます。SOCKS5 は TCP CONNECT のみをサポートします。

組み込みの **sing-box** エンジンは Shadowsocks、Trojan、VMess、VLESS、AnyTLS、Hysteria/Hysteria2、TUIC などの上流プロトコルに加え、WireGuard、OpenVPN、OpenConnect の接続先に対応します。インポート形式を認識できても、実行可能性やプライバシー条件への適合が保証されるわけではありません。管理画面の能力レポートとインポート結果を確認してください。

## 配置とセキュリティ

- 管理画面を外部公開する場合は、リバースプロキシで TLS を終端し、`PRISM_TRUSTED_PROXIES` をそのプロキシに限定します。
- HTTP CONNECT と SOCKS5 には TCP 接続が必要です。通常の HTTP Tunnel は管理用 Web アクセス向けです。
- 各状態ディレクトリは一つの Prism プロセスが所有します。共有状態クラスタ、インスタンス間のキー失効、利用枠同期は v0.6.0 では提供しません。
- `/healthz` はプロセスの稼働状態を示します。実出口、バックアップ復旧、決済、容量の本番受け入れを代替しません。
- 本番環境の認証情報・秘密鍵、`.env`、データベース、ログ、生成バンドルを公開リポジトリに含めないでください。テスト専用の自己署名キーは `testdata/` に限定します。

## ビルドとテスト

```bash
make verify       # vet、テスト、競合検査、カバレッジ、プロトコル、Web 検査
make test-ui      # Playwright Chromium による UI 検査
make smoke        # 一時環境でのバイナリ E2E 検査
make billing      # ローカル決済フィクスチャを使った HTTP 商用フロー検査
```

`make test-ui` の前に Chromium をインストールしてください：

```bash
npx --prefix internal/api/web playwright install --with-deps chromium
```

## ドキュメント

- [容量計画](docs/CAPACITY.md) · [受信接続](docs/INGRESS.md) · [運用](docs/OPERATIONS.md)
- [マルチテナント設計](docs/MULTI_TENANT.md) · [復旧](docs/RECOVERY.md) · [ライブ受け入れ](docs/LIVE_ACCEPTANCE.md)
- 詳細な英語版 README：[README.md](README.md) · 詳細な簡体字中国語版：[README_zh.md](README_zh.md)

## ライセンス

GNU GPL-3.0。詳細は [LICENSE](LICENSE) を参照してください。
