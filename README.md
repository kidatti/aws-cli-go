# aws-documents

AWS マルチアカウント環境の構築手順書と Go 製管理 CLI。

管理アカウントの初期セットアップから、AWS Organizations を使った子アカウントの作成・管理までをカバーする。

## 前提条件

- AWS CLI v2.32.0 以上
- AWS アカウントのサインアップが完了していること

## 1. AWS CLI のインストール

`aws login` コマンドには AWS CLI v2.32.0 以上が必要。

### macOS

```bash
curl "https://awscli.amazonaws.com/AWSCLIV2.pkg" -o "AWSCLIV2.pkg"
sudo installer -pkg AWSCLIV2.pkg -target /
rm AWSCLIV2.pkg
```

### Linux

```bash
curl "https://awscli.amazonaws.com/awscli-exe-linux-x86_64.zip" -o "awscliv2.zip"
unzip awscliv2.zip
sudo ./aws/install
rm -rf awscliv2.zip aws
```

### バージョン確認

```bash
aws --version
# aws-cli/2.32.0 以上であること
```

## 2. ルートユーザーで `aws login`

管理者ユーザーを作成するため、まずルートユーザーでログインする。
`aws login` はブラウザ認証を使うため、アクセスキーは不要。

```bash
aws login --profile root-bootstrap
export AWS_PROFILE="root-bootstrap"
```

ブラウザが開くので、ルートユーザー（サインアップ時のメールアドレス）でサインインする。

リージョンの入力を求められた場合。

```
AWS Region [us-east-1]: ap-northeast-1
```

### アカウント情報の確認

```bash
aws sts get-caller-identity
```

### アカウントエイリアスの設定

```bash
aws iam create-account-alias --account-alias "my-company-main"
```

## 3. IAM パスワードポリシーの設定

NIST SP 800-63B に準拠した構成。
定期変更の強制と複雑さ要件は非推奨のため設定しない。長さを重視する。

```bash
aws iam update-account-password-policy \
  --minimum-password-length 15 \
  --no-require-symbols \
  --no-require-numbers \
  --no-require-uppercase-characters \
  --no-require-lowercase-characters \
  --no-max-password-age \
  --password-reuse-prevention 24
```

| パラメータ | 値 | 理由 |
|---|---|---|
| `--minimum-password-length` | 15 | NIST 推奨: 特権アカウントは 15 文字以上 |
| `--no-require-*` | - | 複雑さ要件は予測可能なパターンを生むため非推奨 |
| `--no-max-password-age` | - | 定期変更の強制は非推奨。侵害時のみ変更する |
| `--password-reuse-prevention` | 24 | 過去 24 個のパスワード再利用を禁止 |

## 4. 管理用 IAM ユーザーの作成

### IAM グループの作成

```bash
aws iam create-group --group-name Administrators
```

### ポリシーのアタッチ

AdministratorAccess と、`aws login` に必要な SignInLocalDevelopmentAccess を付与する。

```bash
aws iam attach-group-policy \
  --group-name Administrators \
  --policy-arn arn:aws:iam::aws:policy/AdministratorAccess

aws iam attach-group-policy \
  --group-name Administrators \
  --policy-arn arn:aws:iam::aws:policy/SignInLocalDevelopmentAccess
```

### IAM ユーザーの作成

```bash
aws iam create-user --user-name admin
```

### ユーザーをグループに追加

```bash
aws iam add-user-to-group \
  --user-name admin \
  --group-name Administrators
```

### コンソールログイン用パスワードの設定

`aws login` はコンソール資格情報を利用するため、コンソールへのログインパスワードが必要。

```bash
aws iam create-login-profile \
  --user-name admin \
  --password '<初期パスワード>' \
  --password-reset-required
```

> **Note:** このユーザーにアクセスキーは発行しない。
> CLI アクセスはすべて `aws login` 経由の一時認証情報で行う。

## 5. ルートユーザーから管理用 IAM ユーザーへの切り替え

まず、初期設定に使用したルートユーザーのセッションを削除する。

```bash
aws logout --profile root-bootstrap
```

### ログイン

```bash
aws login --profile main-account
export AWS_PROFILE="main-account"
```

ブラウザが自動的に開くので、上記で作成した admin ユーザーの認証情報でサインインする。

リージョンの入力を求められた場合。

```
AWS Region [us-east-1]: ap-northeast-1
```

ブラウザが使えない環境の場合は `--remote` オプションを使用する。

```bash
aws login --remote
# 表示される URL をブラウザで開き、認証コードを入力する
```

### 接続確認

```bash
aws sts get-caller-identity
```

### 生成される設定ファイル

`aws login` により `~/.aws/config` に以下のようなプロファイルが自動生成される。

```ini
[default]
login_session = arn:aws:iam::123456789012:user/admin
region = ap-northeast-1
```

一時認証情報は `~/.aws/login/cache` にキャッシュされ、15 分ごとに自動更新される。セッションは最大 12 時間有効。

## 6. 管理用 IAM ユーザーセッションの確認

現在の CLI セッションが管理用 IAM ユーザーであることを確認する。

```bash
aws sts get-caller-identity
```

## 7. AWS Organizations の作成

子アカウント作成の前提条件として Organizations を有効にする。

```bash
aws organizations create-organization --feature-set ALL
```

### 確認

```bash
aws organizations describe-organization \
  --query 'Organization.{Id:Id,MasterAccountId:MasterAccountId,FeatureSet:FeatureSet}' \
  --output table
```

## 8. 請求アラームの設定

CloudWatch アラームを作成する前に、管理アカウントの Billing and Cost
Management コンソールで **Billing preferences** → **Alert preferences** を開き、
**Receive CloudWatch Billing Alerts** を有効にする。初回の有効化後、メトリクスが
表示されるまで約15分かかる場合がある。

### SNS トピックの作成（us-east-1 リージョン）

請求アラームは us-east-1 で設定する必要がある。

```bash
TOPIC_ARN=$(aws sns create-topic \
  --name billing-alarm \
  --region us-east-1 \
  --query 'TopicArn' \
  --output text)

echo "Topic ARN: $TOPIC_ARN"
```

### メール通知の登録

```bash
aws sns subscribe \
  --topic-arn "$TOPIC_ARN" \
  --protocol email \
  --notification-endpoint "your-email@example.com" \
  --region us-east-1
```

登録後、確認メールが届くので承認する。

### CloudWatch アラームの作成

月額 $10 を超えた場合に通知する例。

```bash
aws cloudwatch put-metric-alarm \
  --alarm-name "billing-alarm-10usd" \
  --alarm-description "Billing exceeds $10" \
  --metric-name EstimatedCharges \
  --namespace AWS/Billing \
  --statistic Maximum \
  --period 21600 \
  --threshold 10 \
  --comparison-operator GreaterThanThreshold \
  --dimensions Name=Currency,Value=USD \
  --evaluation-periods 1 \
  --alarm-actions "$TOPIC_ARN" \
  --region us-east-1
```

### 確認

```bash
aws cloudwatch describe-alarms \
  --alarm-names "billing-alarm-10usd" \
  --region us-east-1 \
  --query 'MetricAlarms[].{Name:AlarmName,Threshold:Threshold,State:StateValue}' \
  --output table
```

## 9. CloudTrail の有効化

### ログ保存用 S3 バケットの作成

```bash
ACCOUNT_ID=$(aws sts get-caller-identity --query 'Account' --output text)
BUCKET_NAME="cloudtrail-logs-${ACCOUNT_ID}"

aws s3api create-bucket \
  --bucket "$BUCKET_NAME" \
  --region ap-northeast-1 \
  --create-bucket-configuration LocationConstraint=ap-northeast-1
```

### バケットポリシーの設定

```bash
aws s3api put-bucket-policy \
  --bucket "$BUCKET_NAME" \
  --policy "{
    \"Version\": \"2012-10-17\",
    \"Statement\": [
      {
        \"Sid\": \"AWSCloudTrailAclCheck\",
        \"Effect\": \"Allow\",
        \"Principal\": {\"Service\": \"cloudtrail.amazonaws.com\"},
        \"Action\": \"s3:GetBucketAcl\",
        \"Resource\": \"arn:aws:s3:::${BUCKET_NAME}\"
      },
      {
        \"Sid\": \"AWSCloudTrailWrite\",
        \"Effect\": \"Allow\",
        \"Principal\": {\"Service\": \"cloudtrail.amazonaws.com\"},
        \"Action\": \"s3:PutObject\",
        \"Resource\": \"arn:aws:s3:::${BUCKET_NAME}/AWSLogs/${ACCOUNT_ID}/*\",
        \"Condition\": {\"StringEquals\": {\"s3:x-amz-acl\": \"bucket-owner-full-control\"}}
      }
    ]
  }"
```

### CloudTrail の作成

```bash
aws cloudtrail create-trail \
  --name management-trail \
  --s3-bucket-name "$BUCKET_NAME" \
  --is-multi-region-trail \
  --enable-log-file-validation
```

### ログ記録の開始

```bash
aws cloudtrail start-logging --name management-trail
```

### 確認

```bash
aws cloudtrail get-trail-status --name management-trail \
  --query '{IsLogging:IsLogging,LatestDeliveryTime:LatestDeliveryTime}'
```

## セットアップ完了後の確認

```bash
echo "=== アカウント情報 ==="
aws sts get-caller-identity --output table

echo ""
echo "=== IAM ユーザー ==="
aws iam list-users \
  --query 'Users[].{UserName:UserName,CreateDate:CreateDate}' \
  --output table

echo ""
echo "=== CloudTrail ==="
aws cloudtrail get-trail-status --name management-trail \
  --query '{IsLogging:IsLogging}' --output table

echo ""
echo "=== 請求アラーム ==="
aws cloudwatch describe-alarms \
  --region us-east-1 \
  --query 'MetricAlarms[].{Name:AlarmName,State:StateValue}' \
  --output table
```

## ログアウト

```bash
# ログアウト
aws logout

# 全プロファイルのログアウト
aws logout --all
```

## 次のステップ

管理アカウントの初期セットアップが完了したら、後述の Go 製
`aws-documents` CLI を使って子アカウントを作成する。

## AWS Organizations CLI

Organizations のセットアップとアカウント管理には Go 製の
`aws-documents` CLI を使用する。認証処理は CLI に含めず、先に AWS CLI の
`aws login` を実行する。

### Go と goenv の準備

```bash
brew install goenv

# zsh を使用する場合
echo 'export GOENV_ROOT="$HOME/.goenv"' >> ~/.zshrc
echo 'export PATH="$GOENV_ROOT/bin:$PATH"' >> ~/.zshrc
echo 'eval "$(goenv init -)"' >> ~/.zshrc
exec zsh

cd /path/to/aws-documents
goenv install -s "$(cat .go-version)"
goenv exec go version
```

### ビルド

```bash
make build
./bin/aws-documents version
```

### 認証と基本操作

```bash
aws login --profile main-account

./bin/aws-documents --profile main-account organization show
./bin/aws-documents --profile main-account organization setup
```

### アカウント作成

```bash
./bin/aws-documents --profile main-account account create \
  --email "new-account@example.com" \
  --name "new-project-account"

# OU への移動と AssumeRole プロファイル作成も一括で行う場合
./bin/aws-documents --profile main-account account create \
  --email "new-account@example.com" \
  --name "new-project-account" \
  --ou "ou-xxxx-xxxxxxxx" \
  --access-profile "new-project-account"
```

アカウント作成処理の既定タイムアウトは30分。必要に応じて
`--timeout 60m` のように変更できる。

### OU とアカウントの管理

```bash
./bin/aws-documents --profile main-account ou list
./bin/aws-documents --profile main-account ou create "Development"
./bin/aws-documents --profile main-account ou create --parent "ou-xxxx-parent" "TeamA"
./bin/aws-documents --profile main-account ou delete "ou-xxxx-target"

./bin/aws-documents --profile main-account account list
./bin/aws-documents --profile main-account account show "123456789012"
./bin/aws-documents --profile main-account account move \
  "123456789012" "ou-xxxx-destination"
./bin/aws-documents --profile main-account account close "123456789012"
```

`ou delete` と `account close` は、実行前に `yes` の入力を要求する。

### 新アカウント用プロファイルの設定

```bash
./bin/aws-documents --profile main-account access setup \
  "123456789012" "new-project-account"

aws sts get-caller-identity --profile new-project-account
```
