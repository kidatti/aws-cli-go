# aws-cli-go

AWS マルチアカウント環境にて AWS CLI を簡易的に利用できるようにするためのツール

最初に作成した AWS アカウントを AWS Organizations の管理アカウントとし、
用途ごとのメンバーアカウントと OU（組織単位）を管理する。

## 初期状態からの流れ

1. 最初の AWS アカウントへログインする
2. AWS Organizations と OU を作成する
3. 用途ごとのメンバーアカウントを追加する
4. アカウントを OU 間で移動して整理する
5. 不要になったメンバーアカウントを閉鎖し、空になった OU を削除する

AWS Organizations では、最初のアカウントが「管理アカウント」、追加したアカウントが
「メンバーアカウント」になる。管理アカウントは組織全体の請求と管理を担うため、
通常のワークロードはメンバーアカウントへ配置する。

## 前提条件

- AWS アカウントのサインアップが完了していること
- AWS CLI がインストールされており、`aws login` が使えること

### AWS CLI 確認

```bash
aws --version
```

## 最初の AWS アカウントへログイン

```bash
aws login --profile main-account
```

ログイン後の操作では、`aws-cli-go` に同じプロファイルを指定する。

## AWS Organizations とアカウントの管理

### グローバルオプション

グローバルオプションはコマンドの前後どちらにも指定できる。

| オプション | 説明 | 既定値 |
|---|---|---|
| `--profile <name>` | `aws login` 済みの AWS プロファイル | `AWS_PROFILE` または `default` |
| `--region <region>` | AWS リージョン | `AWS_REGION`、`AWS_DEFAULT_REGION` または `ap-northeast-1` |
| `--timeout <duration>` | API 処理全体のタイムアウト | `30m` |

### Organization と OU の違い

Organization は、複数の AWS アカウントをまとめて管理する全体の単位。1つの管理アカウント、
Root、OU、メンバーアカウントから構成される。

OU（Organizational Unit）は、Organization 内のアカウントを用途や管理ルールごとにまとめる
ためのグループ。OU 自体は AWS アカウントではなく、リソースの作成や請求は発生しない。

| 項目 | Organization | OU |
|---|---|---|
| 役割 | 複数アカウント全体の管理 | アカウントの分類とポリシー適用 |
| 作成数 | 管理アカウントにつき1つ | Organization 内に複数作成可能 |
| 含められるもの | Root、OU、AWS アカウント | 子 OU、メンバーアカウント |
| 階層 | 最上位 | Root または別の OU の下 |

簡単な構成例:

```text
Organization
└── Root
    ├── 管理アカウント
    ├── Production OU
    │   ├── 本番アカウント
    │   └── 共通サービスアカウント
    ├── Development OU
    │   └── 開発アカウント
    └── Sandbox OU
        └── 検証アカウント
```

OU にポリシーを設定すると、配下の子 OU とメンバーアカウントへ継承される。管理アカウントは
常に Root に置かれ、OU へ移動できない。

### 1. AWS Organizations の作成

最初に作成した AWS アカウントが Organizations の管理アカウントになる。

```bash
aws-cli-go organization setup
aws-cli-go organization show
```

`organization setup` は、Organizations が存在しない場合に全機能モードで作成する。
作成時には管理アカウントだけが Root 直下に存在する。AWS からメールアドレス確認の
案内が届いた場合は、24時間以内に確認を完了する。

### 2. OU の作成

OU は組織図ではなく、同じ管理ルールを適用するアカウントのまとまりとして設計する。
まずは `Production`、`Development`、`Sandbox` など、用途の異なる単位に分ける。

```bash
aws-cli-go ou create "Production"
aws-cli-go ou create "Development"
aws-cli-go ou create "Sandbox"
aws-cli-go ou list
```

`--parent` を省略すると Root 直下に作成する。OU の下に OU を作る場合は、親 OU の ID を 指定する。

```bash
aws-cli-go ou create \
  --parent "ou-xxxx-parent" "TeamA"
```

### 3. AWSアカウントの追加

AWSアカウントごとに、他の AWS アカウントで使用していないメールアドレスを指定する。
移動先は `--ou <OU ID>` または `--ou-name <OU名>` で指定する。両方は同時に指定できない。

```bash
aws-cli-go account create \
  --email "aws+system-a@example.com" \
  --name "systemA" \
  --ou-name "Production"
```

### 4. アカウントの確認と接続

```bash
aws-cli-go --profile main-account account list
aws-cli-go --profile main-account account show "123456789012"

aws sts get-caller-identity --profile production
```

`--access-profile` を指定せずに作成した場合は、後から接続プロファイルを追加できる。

```bash
aws-cli-go --profile main-account access setup \
  "123456789012" "production"
```

### 5. アカウントを OU 間で移動する

```bash
aws-cli-go account move \
  "123456789012" "Production"
```

移動先にはOU名または `ou-...` 形式のOU IDを指定できる。同じ名前のOUが複数ある場合は、
OU IDを指定する。

移動先 OU にポリシーが設定されている場合、移動したアカウントはその OU と上位 OU の
ポリシーを継承する。移動前に、必要な操作が禁止されないことを確認する。

### 6. 不要なメンバーアカウントを閉鎖する

アカウントの閉鎖前に、次の項目を確認する。

- 必要なデータと監査ログを退避した
- 稼働中のリソース、サブスクリプション、Marketplace 契約を確認した
- 未払い料金と、閉鎖後に発生する可能性がある料金を確認した
- 閉鎖対象が管理アカウントではないことを確認した

```bash
aws-cli-go --profile main-account account show "123456789012"
aws-cli-go --profile main-account account close "123456789012"
# 内容を確認し、閉鎖する場合だけ yes を入力する
```

閉鎖は非同期で進み、アカウントは `PENDING_CLOSURE` を経て `SUSPENDED` になる。
閉鎖後90日間は AWS Support を通して再開できるが、その後は恒久的に閉鎖される。
管理アカウントは `account close` では閉鎖できない。

### 7. 空になった OU を削除する

OU は、配下のアカウントと子 OU をすべて移動または削除して空にしてから削除する。

```bash
aws-cli-go --profile main-account ou delete "ou-xxxx-target"
# 内容を確認し、削除する場合だけ yes を入力する
```

### 8. 組織から外す場合と閉鎖する場合の違い

アカウントを組織から外す操作は、アカウントの閉鎖ではない。外したアカウントは
スタンドアロンアカウントとして存続し、以後の料金を自身で支払う。この CLI は
組織から外す操作には対応していない。

```bash
aws organizations remove-account-from-organization \
  --account-id "123456789012" \
  --profile main-account
```

Organizations で作成したアカウントには、支払い方法などスタンドアロン運用に必要な
情報が登録されていない場合がある。組織から外す前に、対象アカウント側で必要な情報を
登録する。

### 9. Organizations または管理アカウントを廃止する

Organizations 自体を削除するには、先にすべてのメンバーアカウントを組織から外す必要が
ある。閉鎖中のメンバーアカウントは、恒久的に閉鎖されるまで組織の削除を妨げる場合がある。

```bash
aws organizations delete-organization --profile main-account
```

Organizations の削除は管理アカウントを閉鎖せず、スタンドアロンアカウントへ戻す。
管理アカウントそのものを閉鎖する場合は、Organizations の整理後にルートユーザーで
AWS Management Console へサインインし、**アカウント** 画面から閉鎖する。管理アカウントの
閉鎖は CLI/API では実行できない。
