package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/organizations"
	orgtypes "github.com/aws/aws-sdk-go-v2/service/organizations/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"
)

const version = "0.1.0"

var (
	ouIDPattern     = regexp.MustCompile(`^ou-[a-z0-9]{4,32}-[a-z0-9]{8,32}$`)
	parentIDPattern = regexp.MustCompile(`^(r-[a-z0-9]{4,32}|ou-[a-z0-9]{4,32}-[a-z0-9]{8,32})$`)
)

type application struct {
	org     *organizations.Client
	sts     *sts.Client
	profile string
	region  string
	input   *bufio.Reader
	output  io.Writer
}

type globalOptions struct {
	profile string
	region  string
	timeout time.Duration
}

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		printUsage()
		return nil
	}
	if args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printUsage()
		return nil
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Println(version)
		return nil
	}

	global, commandArgs, err := parseGlobal(args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, global.timeout)
	defer cancel()

	cfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithSharedConfigProfile(global.profile),
		awsconfig.WithRegion(global.region),
	)
	if err != nil {
		return fmt.Errorf("AWSプロファイル %q の読み込み: %w", global.profile, err)
	}
	app := &application{
		org: organizations.NewFromConfig(cfg), sts: sts.NewFromConfig(cfg),
		profile: global.profile, region: global.region,
		input: bufio.NewReader(os.Stdin), output: os.Stdout,
	}
	if err := app.verifyIdentity(ctx); err != nil {
		return err
	}
	return app.dispatch(ctx, commandArgs)
}

func parseGlobal(args []string) (globalOptions, []string, error) {
	profile := envOr("AWS_PROFILE", "default")
	region := envOr("AWS_REGION", envOr("AWS_DEFAULT_REGION", "ap-northeast-1"))
	timeout := 30 * time.Minute

	remaining := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--profile":
			i++
			if i >= len(args) {
				return globalOptions{}, nil, errors.New("--profile に値が必要です")
			}
			profile = args[i]
		case "--region":
			i++
			if i >= len(args) {
				return globalOptions{}, nil, errors.New("--region に値が必要です")
			}
			region = args[i]
		case "--timeout":
			i++
			if i >= len(args) {
				return globalOptions{}, nil, errors.New("--timeout に値が必要です")
			}
			var err error
			timeout, err = time.ParseDuration(args[i])
			if err != nil || timeout <= 0 {
				return globalOptions{}, nil, fmt.Errorf("不正な --timeout: %q", args[i])
			}
		default:
			remaining = append(remaining, args[i])
		}
	}
	if len(remaining) == 0 {
		return globalOptions{}, nil, errors.New("コマンドを指定してください")
	}
	return globalOptions{profile: profile, region: region, timeout: timeout}, remaining, nil
}

func (a *application) verifyIdentity(ctx context.Context) error {
	out, err := a.sts.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return fmt.Errorf("認証確認に失敗しました。先に `aws login --profile %s` を実行してください: %w", a.profile, err)
	}
	fmt.Printf("AWS Profile: %s  Account: %s  ARN: %s\n\n", a.profile, aws.ToString(out.Account), aws.ToString(out.Arn))
	return nil
}

func (a *application) dispatch(ctx context.Context, args []string) error {
	if len(args) < 2 {
		return errors.New("`organization|account|ou|access` とサブコマンドを指定してください")
	}
	switch args[0] {
	case "organization":
		return a.organization(ctx, args[1:])
	case "account":
		return a.account(ctx, args[1:])
	case "ou":
		return a.ou(ctx, args[1:])
	case "access":
		return a.access(ctx, args[1:])
	default:
		return fmt.Errorf("不明なコマンド: %s", args[0])
	}
}

func (a *application) organization(ctx context.Context, args []string) error {
	switch args[0] {
	case "show":
		out, err := a.org.DescribeOrganization(ctx, &organizations.DescribeOrganizationInput{})
		if err != nil {
			return err
		}
		o := out.Organization
		fmt.Printf("Organization ID: %s\nManagement Account ID: %s\nManagement Account Email: %s\nFeature Set: %s\n",
			aws.ToString(o.Id), aws.ToString(o.MasterAccountId), aws.ToString(o.MasterAccountEmail), o.FeatureSet)
		roots, err := a.org.ListRoots(ctx, &organizations.ListRootsInput{})
		if err != nil {
			return err
		}
		for _, root := range roots.Roots {
			fmt.Printf("Root ID: %s\n", aws.ToString(root.Id))
			for _, p := range root.PolicyTypes {
				fmt.Printf("Policy: %s (%s)\n", p.Type, p.Status)
			}
		}
		return nil
	case "setup":
		fs := flag.NewFlagSet("organization setup", flag.ContinueOnError)
		featureSet := fs.String("feature-set", "ALL", "ALL または CONSOLIDATED_BILLING")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *featureSet != "ALL" && *featureSet != "CONSOLIDATED_BILLING" {
			return errors.New("--feature-set は ALL または CONSOLIDATED_BILLING です")
		}
		out, err := a.org.DescribeOrganization(ctx, &organizations.DescribeOrganizationInput{})
		if err == nil {
			fmt.Printf("Organization は既に存在します: %s\n", aws.ToString(out.Organization.Id))
			return nil
		}
		if !isAWSAPIError(err, "AWSOrganizationsNotInUseException") {
			return fmt.Errorf("Organization確認: %w", err)
		}
		created, err := a.org.CreateOrganization(ctx, &organizations.CreateOrganizationInput{FeatureSet: orgtypes.OrganizationFeatureSet(*featureSet)})
		if err != nil {
			return fmt.Errorf("Organization作成: %w", err)
		}
		fmt.Printf("Organization を作成しました: %s\n", aws.ToString(created.Organization.Id))
		return nil
	default:
		return fmt.Errorf("不明な organization サブコマンド: %s", args[0])
	}
}

func (a *application) account(ctx context.Context, args []string) error {
	switch args[0] {
	case "create":
		return a.createAccount(ctx, args[1:])
	case "list":
		return a.listAccounts(ctx)
	case "show":
		if len(args) > 2 {
			return errors.New("Usage: account show <account-id>")
		}
		accountID, err := a.requiredArgument(args, 1, "Account ID: ")
		if err != nil {
			return err
		}
		out, err := a.org.DescribeAccount(ctx, &organizations.DescribeAccountInput{AccountId: aws.String(accountID)})
		if err != nil {
			return err
		}
		printAccount(out.Account)
		parents, err := a.org.ListParents(ctx, &organizations.ListParentsInput{ChildId: aws.String(accountID)})
		if err != nil {
			return err
		}
		for _, p := range parents.Parents {
			fmt.Printf("Parent: %s (%s)\n", aws.ToString(p.Id), p.Type)
		}
		return nil
	case "move":
		if len(args) > 3 {
			return errors.New("Usage: account move <account-id> <destination-parent-id-or-name>")
		}
		accountID, err := a.requiredArgument(args, 1, "Account ID: ")
		if err != nil {
			return err
		}
		destination, err := a.requiredArgument(args, 2, "移動先 Parent ID: ")
		if err != nil {
			return err
		}
		return a.moveAccount(ctx, accountID, destination)
	case "close":
		if len(args) > 2 {
			return errors.New("Usage: account close <account-id>")
		}
		accountID, err := a.requiredArgument(args, 1, "Account ID: ")
		if err != nil {
			return err
		}
		out, err := a.org.DescribeAccount(ctx, &organizations.DescribeAccountInput{AccountId: aws.String(accountID)})
		if err != nil {
			return err
		}
		printAccount(out.Account)
		if !a.confirm("このアカウントを閉鎖しますか? [yes/no]: ") {
			fmt.Println("キャンセルしました")
			return nil
		}
		_, err = a.org.CloseAccount(ctx, &organizations.CloseAccountInput{AccountId: aws.String(accountID)})
		if err != nil {
			return err
		}
		fmt.Printf("アカウント %s の閉鎖を開始しました\n", accountID)
		return nil
	default:
		return fmt.Errorf("不明な account サブコマンド: %s", args[0])
	}
}

func (a *application) createAccount(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("account create", flag.ContinueOnError)
	email := fs.String("email", "", "新規アカウントのメールアドレス")
	name := fs.String("name", "", "アカウント名")
	ouID := fs.String("ou", "", "作成後の移動先OU ID")
	ouName := fs.String("ou-name", "", "作成後の移動先OU名")
	role := fs.String("role-name", "OrganizationAccountAccessRole", "管理ロール名")
	billing := fs.String("billing-access", "ALLOW", "IAMユーザーの請求アクセス: ALLOW または DENY")
	interval := fs.Duration("poll-interval", 5*time.Second, "作成状態の確認間隔")
	accessProfile := fs.String("access-profile", "", "作成するAssumeRoleプロファイル名（省略時は作成しない）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	destination, err := accountDestination(*ouID, *ouName)
	if err != nil {
		return err
	}
	if *email == "" {
		value, err := a.prompt("メールアドレス: ")
		if err != nil {
			return err
		}
		*email = value
	}
	if *name == "" {
		value, err := a.prompt("アカウント名: ")
		if err != nil {
			return err
		}
		*name = value
	}
	if *billing != "ALLOW" && *billing != "DENY" {
		return errors.New("--billing-access は ALLOW または DENY です")
	}
	if *interval <= 0 {
		return errors.New("--poll-interval は正の時間を指定してください")
	}
	created, err := a.org.CreateAccount(ctx, &organizations.CreateAccountInput{
		Email: aws.String(*email), AccountName: aws.String(*name), RoleName: aws.String(*role),
		IamUserAccessToBilling: orgtypes.IAMUserAccessToBilling(*billing),
	})
	if err != nil {
		return fmt.Errorf("アカウント作成開始: %w", err)
	}
	requestID := aws.ToString(created.CreateAccountStatus.Id)
	fmt.Printf("Request ID: %s\n", requestID)

	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	var accountID string
	for {
		status, err := a.org.DescribeCreateAccountStatus(ctx, &organizations.DescribeCreateAccountStatusInput{CreateAccountRequestId: aws.String(requestID)})
		if err != nil {
			return fmt.Errorf("作成状態確認: %w", err)
		}
		s := status.CreateAccountStatus
		fmt.Printf("Status: %s\n", s.State)
		switch s.State {
		case orgtypes.CreateAccountStateSucceeded:
			accountID = aws.ToString(s.AccountId)
		case orgtypes.CreateAccountStateFailed:
			return fmt.Errorf("アカウント作成失敗: %s", s.FailureReason)
		}
		if accountID != "" {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("アカウント作成待機: %w", ctx.Err())
		case <-ticker.C:
		}
	}
	if destination != "" {
		if err := a.moveAccount(ctx, accountID, destination); err != nil {
			return fmt.Errorf("アカウント %s は作成済みですが、%w", accountID, err)
		}
	}
	if *accessProfile != "" {
		if err := a.setupAccess(ctx, accountID, *accessProfile, *role); err != nil {
			return err
		}
	}
	fmt.Printf("\n作成完了\nAccount ID: %s\n", accountID)
	printSwitchRoleURL(accountID, *role, *name)
	return nil
}

func accountDestination(ouID, ouName string) (string, error) {
	if ouID != "" && ouName != "" {
		return "", errors.New("--ou と --ou-name は同時に指定できません")
	}
	if ouID != "" && !ouIDPattern.MatchString(ouID) {
		return "", errors.New("--ou は ou- で始まるOU IDを指定してください。OU名は --ou-name で指定します")
	}
	if ouID != "" {
		return ouID, nil
	}
	return ouName, nil
}

func (a *application) listAccounts(ctx context.Context) error {
	p := organizations.NewListAccountsPaginator(a.org, &organizations.ListAccountsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, account := range page.Accounts {
			printAccount(&account)
			printSwitchRoleURL(aws.ToString(account.Id), "OrganizationAccountAccessRole", aws.ToString(account.Name))
		}
	}
	return nil
}

func (a *application) moveAccount(ctx context.Context, accountID, destination string) error {
	destinationID, err := a.resolveParentID(ctx, destination)
	if err != nil {
		return err
	}
	parents, err := a.org.ListParents(ctx, &organizations.ListParentsInput{ChildId: aws.String(accountID)})
	if err != nil {
		return err
	}
	if len(parents.Parents) != 1 {
		return fmt.Errorf("移動元を一意に特定できません: %d件", len(parents.Parents))
	}
	source := aws.ToString(parents.Parents[0].Id)
	_, err = a.org.MoveAccount(ctx, &organizations.MoveAccountInput{AccountId: aws.String(accountID), SourceParentId: aws.String(source), DestinationParentId: aws.String(destinationID)})
	if err != nil {
		return fmt.Errorf("アカウント移動: %w", err)
	}
	fmt.Printf("アカウント %s を %s から %s へ移動しました\n", accountID, source, destinationID)
	return nil
}

func (a *application) resolveParentID(ctx context.Context, destination string) (string, error) {
	if parentIDPattern.MatchString(destination) {
		return destination, nil
	}

	rootID, err := a.rootID(ctx)
	if err != nil {
		return "", err
	}
	matches, err := a.findOUsByName(ctx, rootID, destination)
	if err != nil {
		return "", err
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("OU %q が見つかりません。`ou list` で名前またはIDを確認してください", destination)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("OU名 %q が複数あります。OU IDを指定してください: %s", destination, strings.Join(matches, ", "))
	}
}

func (a *application) findOUsByName(ctx context.Context, parentID, name string) ([]string, error) {
	p := organizations.NewListOrganizationalUnitsForParentPaginator(a.org, &organizations.ListOrganizationalUnitsForParentInput{ParentId: aws.String(parentID)})
	var matches []string
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, ou := range page.OrganizationalUnits {
			ouID := aws.ToString(ou.Id)
			if aws.ToString(ou.Name) == name {
				matches = append(matches, ouID)
			}
			children, err := a.findOUsByName(ctx, ouID, name)
			if err != nil {
				return nil, err
			}
			matches = append(matches, children...)
		}
	}
	return matches, nil
}

func (a *application) ou(ctx context.Context, args []string) error {
	switch args[0] {
	case "list":
		parent, rest, err := a.parentFlag(ctx, args[1:])
		if err != nil {
			return err
		}
		if len(rest) != 0 {
			return errors.New("Usage: ou list [--parent <id>]")
		}
		p := organizations.NewListOrganizationalUnitsForParentPaginator(a.org, &organizations.ListOrganizationalUnitsForParentInput{ParentId: aws.String(parent)})
		for p.HasMorePages() {
			page, err := p.NextPage(ctx)
			if err != nil {
				return err
			}
			for _, ou := range page.OrganizationalUnits {
				fmt.Printf("%s\t%s\n", aws.ToString(ou.Id), aws.ToString(ou.Name))
			}
		}
		return nil
	case "create":
		fs := flag.NewFlagSet("ou create", flag.ContinueOnError)
		parent := fs.String("parent", "", "親Root/OU ID")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() > 1 {
			return errors.New("Usage: ou create [--parent <id>] <name>")
		}
		name, err := a.requiredArgument(fs.Args(), 0, "OU名: ")
		if err != nil {
			return err
		}
		if *parent == "" {
			var err error
			*parent, err = a.rootID(ctx)
			if err != nil {
				return err
			}
		}
		out, err := a.org.CreateOrganizationalUnit(ctx, &organizations.CreateOrganizationalUnitInput{ParentId: aws.String(*parent), Name: aws.String(name)})
		if err != nil {
			return err
		}
		fmt.Printf("OUを作成しました: %s\t%s\n", aws.ToString(out.OrganizationalUnit.Id), aws.ToString(out.OrganizationalUnit.Name))
		return nil
	case "delete":
		if len(args) > 2 {
			return errors.New("Usage: ou delete <ou-id>")
		}
		ouID, err := a.requiredArgument(args, 1, "OU ID: ")
		if err != nil {
			return err
		}
		if !a.confirm(fmt.Sprintf("OU %s を削除しますか? [yes/no]: ", ouID)) {
			fmt.Println("キャンセルしました")
			return nil
		}
		_, err = a.org.DeleteOrganizationalUnit(ctx, &organizations.DeleteOrganizationalUnitInput{OrganizationalUnitId: aws.String(ouID)})
		if err != nil {
			return err
		}
		fmt.Printf("OU %s を削除しました\n", ouID)
		return nil
	default:
		return fmt.Errorf("不明な ou サブコマンド: %s", args[0])
	}
}

func (a *application) parentFlag(ctx context.Context, args []string) (string, []string, error) {
	fs := flag.NewFlagSet("parent", flag.ContinueOnError)
	parent := fs.String("parent", "", "親Root/OU ID")
	if err := fs.Parse(args); err != nil {
		return "", nil, err
	}
	if *parent == "" {
		id, err := a.rootID(ctx)
		if err != nil {
			return "", nil, err
		}
		*parent = id
	}
	return *parent, fs.Args(), nil
}

func (a *application) rootID(ctx context.Context) (string, error) {
	out, err := a.org.ListRoots(ctx, &organizations.ListRootsInput{})
	if err != nil {
		return "", err
	}
	if len(out.Roots) != 1 {
		return "", fmt.Errorf("Rootを一意に特定できません: %d件", len(out.Roots))
	}
	return aws.ToString(out.Roots[0].Id), nil
}

func (a *application) access(ctx context.Context, args []string) error {
	if args[0] != "setup" {
		return fmt.Errorf("不明な access サブコマンド: %s", args[0])
	}
	fs := flag.NewFlagSet("access setup", flag.ContinueOnError)
	role := fs.String("role-name", "OrganizationAccountAccessRole", "AssumeRole先ロール名")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() > 2 {
		return errors.New("Usage: access setup [--role-name <name>] <account-id> <profile-name>")
	}
	accountID, err := a.requiredArgument(fs.Args(), 0, "Account ID: ")
	if err != nil {
		return err
	}
	profileName, err := a.requiredArgument(fs.Args(), 1, "作成するプロファイル名: ")
	if err != nil {
		return err
	}
	return a.setupAccess(ctx, accountID, profileName, *role)
}

func (a *application) setupAccess(ctx context.Context, accountID, profileName, roleName string) error {
	if !regexp.MustCompile(`^[0-9]{12}$`).MatchString(accountID) {
		return errors.New("account-id は12桁の数字で指定してください")
	}
	if strings.TrimSpace(profileName) == "" || strings.ContainsAny(profileName, "\r\n[]") {
		return errors.New("profile-name に使用できない文字が含まれています")
	}
	roleARN := fmt.Sprintf("arn:aws:iam::%s:role/%s", accountID, roleName)
	_, err := a.sts.AssumeRole(ctx, &sts.AssumeRoleInput{RoleArn: aws.String(roleARN), RoleSessionName: aws.String("aws-cli-go-access-test")})
	if err != nil {
		return fmt.Errorf("AssumeRole確認: %w", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	configPath := envOr("AWS_CONFIG_FILE", filepath.Join(home, ".aws", "config"))
	if err := appendProfile(configPath, profileName, roleARN, a.profile, a.region); err != nil {
		return err
	}
	fmt.Printf("プロファイル [%s] を %s に追加しました\n", profileName, configPath)
	return nil
}

func appendProfile(path, name, roleARN, source, region string) error {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	header := "[profile " + name + "]"
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == header {
			return fmt.Errorf("プロファイル %s は既に存在します", name)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "\n%s\nrole_arn = %s\nsource_profile = %s\nregion = %s\n", header, roleARN, source, region)
	return err
}

func printAccount(a *orgtypes.Account) {
	if a == nil {
		return
	}
	fmt.Printf("Account ID: %s\nName: %s\nEmail: %s\nState: %s\nJoined Method: %s\nJoined: %s\n\n",
		aws.ToString(a.Id), aws.ToString(a.Name), aws.ToString(a.Email), a.State, a.JoinedMethod, aws.ToTime(a.JoinedTimestamp).Format(time.RFC3339))
}

func printSwitchRoleURL(accountID, roleName, displayName string) {
	v := url.Values{"account": {accountID}, "roleName": {roleName}, "displayName": {displayName}}
	fmt.Printf("Switch Role URL: https://signin.aws.amazon.com/switchrole?%s\n", v.Encode())
}

func (a *application) requiredArgument(args []string, index int, message string) (string, error) {
	if len(args) > index && strings.TrimSpace(args[index]) != "" {
		return args[index], nil
	}
	return a.prompt(message)
}

func (a *application) prompt(message string) (string, error) {
	if a.input == nil {
		a.input = bufio.NewReader(os.Stdin)
	}
	if a.output == nil {
		a.output = os.Stdout
	}
	for {
		fmt.Fprint(a.output, message)
		line, err := a.input.ReadString('\n')
		value := strings.TrimSpace(line)
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("入力の読み取り: %w", err)
		}
		if value != "" {
			return value, nil
		}
		if errors.Is(err, io.EOF) {
			return "", errors.New("値を入力してください")
		}
		fmt.Fprintln(a.output, "値を入力してください")
	}
}

func (a *application) confirm(message string) bool {
	line, err := a.prompt(message)
	if err != nil {
		return false
	}
	return strings.TrimSpace(line) == "yes"
}

func isAWSAPIError(err error, code string) bool {
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode() == code
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func printUsage() {
	fmt.Print(`aws-cli-go - AWS Organizations 管理CLI

事前認証:
  aws login --profile <profile>

グローバルオプション（コマンドの前後どちらでも指定可能）:
  --profile <name>    AWSプロファイル（既定: AWS_PROFILE または default）
  --region <region>   AWSリージョン（既定: ap-northeast-1）
  --timeout <duration> API処理全体のタイムアウト（既定: 30m）

コマンド:
  organization show
  organization setup [--feature-set ALL]
  account create --email <email> --name <name> [--ou <ou-id> | --ou-name <name>] [--access-profile <name>]
  account list
  account show <account-id>
  account move <account-id> <destination-parent-id-or-name>
  account close <account-id>
  ou list [--parent <root-or-ou-id>]
  ou create [--parent <root-or-ou-id>] <name>
  ou delete <ou-id>
  access setup [--role-name <name>] <account-id> <profile-name>
`)
}
