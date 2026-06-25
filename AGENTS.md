# AGENTS.md

## プロジェクト概要

AWS マルチアカウント環境の構築手順書と Go 製管理 CLI。
ドキュメントは日本語で記述する。

## 構成

- `README.md` — 管理アカウントの初期セットアップ手順書
- `main.go` — AWS Organizations のセットアップ・アカウント管理 CLI
- `main_test.go` — CLI のテスト
- `scripts/organizations/README.md` — 旧スクリプトと Go CLI の対応表
- `.go-version` — goenv で使用する Go バージョン

## コーディング規約

- Go コードは `gofmt` を適用する
- AWS API の呼び出しには AWS SDK for Go v2 を使用する
- AWS アカウント状態は廃止予定の `Status` ではなく `State` を使用する
- ドキュメント内のコマンドはコピー & ペーストで実行可能な状態にする
- パスワードやアカウント ID など環境固有の値はプレースホルダーを使用する

## 注意事項

- AWS CLI は `aws login`（ブラウザ認証）を使用し、アクセスキーは発行しない方針
- Go CLI には `aws login` 済みのプロファイルを `--profile` で明示する
