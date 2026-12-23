#requires -Version 7.3
param(
    [string]$v,
    [string]$github_token_env = 'GITHUB_TOKEN',
    [string]$gitee_token_env = 'GITEE_TOKEN',
    [switch]$BuildOnly
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
if ($BuildOnly -and !$v) {
    $compose = Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'docker-compose.yml')
    if ($compose -notmatch '(?m)^\s*image:\s*rocketmq-console:([0-9.]+)\s*$') {
        throw '无法从 docker-compose.yml 读取镜像版本，请指定 -v'
    }
    $v = $Matches[1]
}
if ($args.Count -or $v -cnotmatch '^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$') {
    throw '用法：./release.ps1 -BuildOnly [-v 1.0.0] 或 ./release.ps1 -v 1.0.0 [-github_token_env NAME] [-gitee_token_env NAME]'
}
$number = $v.TrimStart('v')
$tag = "v$number"
$repo = 'cokolin/rocketmq-console'
$title = "RocketMQ Console $tag"
$files = @('rocketmq-console-linux-amd64.tar','config.example.toml','docker-compose.yml','SHA256SUMS')
function Get-ReleaseCredentialValue([string]$Name, [bool]$Explicit) {
    if ($Name -cnotmatch '\A[A-Za-z_][A-Za-z0-9_]*\z') {
        throw '请提供有效的环境变量名'
    }
    $value = [Environment]::GetEnvironmentVariable($Name, 'Process')
    if ($Explicit -and [string]::IsNullOrWhiteSpace($value)) {
        throw '指定的令牌环境变量为空，请检查当前 PowerShell 进程的环境变量'
    }
    return $value
}

if ($github_token_env -eq $gitee_token_env) { throw '两个平台必须使用不同的令牌变量' }
$githubToken = Get-ReleaseCredentialValue $github_token_env ($PSBoundParameters.ContainsKey('github_token_env'))
$giteeToken = Get-ReleaseCredentialValue $gitee_token_env ($PSBoundParameters.ContainsKey('gitee_token_env'))
$platforms = @(
    @{ Remote='origin'; HostName='github.com'; Api="https://api.github.com/repos/$repo/releases"; Token=$githubToken },
    @{ Remote='gitee'; HostName='gitee.com'; Api="https://gitee.com/api/v5/repos/$repo/releases"; Token=$giteeToken }
)

function New-ConsolePackage {
    if (Get-Command node -ErrorAction SilentlyContinue) {
        node --test tests/i18n.test.cjs
        foreach ($script in Get-ChildItem -LiteralPath src/web -Filter '*.js') {
            node --check $script.FullName
        }
    }
    if ($IsWindows) {
        go test ./...
        go vet ./...
        $old = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
        try {
            $env:GOOS='linux'
            $env:GOARCH='amd64'
            $env:CGO_ENABLED='0'
            New-Item -ItemType Directory -Force target/bin | Out-Null
            go build -trimpath -ldflags "-s -w -X main.consoleVersion=$number" -o target/bin/rocketmq-console ./src
        } finally {
            $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $old
        }
        wsl.exe -u root -e bash build.sh --prebuilt $number
    } else {
        bash build.sh --release $number
    }
}

function Invoke-ReleaseAPI($params, [switch]$AllowMissing) {
    $status = 0
    $result = Invoke-RestMethod @params -MaximumRedirection 0 -SkipHttpErrorCheck -StatusCodeVariable status
    if ($status -eq 404 -and $AllowMissing) { return }
    if ($status -lt 200 -or $status -ge 300) {
        throw "Release API HTTP $status ($($params.Uri))"
    }
    return $result
}

function Publish-ConsolePackage($platform) {
    $api = $platform.Api
    $github = $platform.Remote -eq 'origin'
    $auth = if ($github) { "Bearer $($platform.Token)" } else { "token $($platform.Token)" }
    $headers = @{ Authorization=$auth }
    $release = Invoke-ReleaseAPI @{ Uri="$api/tags/$tag"; Headers=$headers } -AllowMissing
    if (!$release) {
        $notes = "## RocketMQ Console $tag`n`n- Web 管理台支持集群、Topic、消费组、生产者、消息查询及 ACL 管理。`n- 支持多环境 TOML 配置和可选的远程 MCP 端点 /mcp/{环境}，默认关闭。`n`n## Docker 部署（Linux amd64）`n`n1. 下载四个附件到同一目录，执行 sha256sum -c SHA256SUMS 校验镜像。`n2. 首次部署复制 config.example.toml 为 config.toml，按环境填写 NameServer 和权限。升级时请保留实际配置。`n3. 按 docker-compose.yml 注释导入 rocketmq-console:$number 并启动。远程访问请使用 HTTPS。`n`nCommit $head"
        $notesPath = Join-Path $PSScriptRoot "releases/$tag.md"
        if (Test-Path -LiteralPath $notesPath) {
            $notes = (Get-Content -Raw -LiteralPath $notesPath) + "`nCommit $head"
        }
        $body = @{ tag_name=$tag; name=$title; body=$notes; target_commitish=$head }
        if (!$github) { $body.access_token = $platform.Token }
        $release = Invoke-ReleaseAPI @{ Method='Post'; Uri=$api; Headers=$headers; ContentType='application/json'; Body=($body | ConvertTo-Json -Compress) }
    }
    if (!$release.id -or $release.tag_name -ne $tag) { throw 'Release 信息不完整' }
    $assets = if ($github) { $release.assets } else { Invoke-ReleaseAPI @{ Uri="$api/$($release.id)/attach_files"; Headers=$headers } }
    foreach ($file in $files) {
        $item = Get-Item -LiteralPath (Join-Path $package $file)
        $found = $assets | Where-Object { $_.name -ceq $file }
        if ($found) {
            if ($found.size -and $found.size -ne $item.Length) { throw "远端附件大小冲突 $file" }
            if ($found.digest -like 'sha256:*' -and $found.digest -ne "sha256:$((Get-FileHash $item.FullName).Hash)") { throw "附件摘要不匹配 $file" }
            Write-Host "保留已有附件 $file"
            continue
        }
        if ($github) {
            $uri = "https://uploads.github.com/repos/$repo/releases/$($release.id)/assets?name=$file"
            $asset = Invoke-ReleaseAPI @{ Uri=$uri; Method='Post'; Headers=$headers; InFile=$item.FullName; ContentType='application/octet-stream' }
        } else {
            $form = @{ file=$item }
            $asset = Invoke-ReleaseAPI @{ Uri="$api/$($release.id)/attach_files"; Method='Post'; Headers=$headers; Form=$form }
        }
        if (!$asset.id -and !$asset.browser_download_url) { throw "附件上传未确认 $file" }
        Write-Host "$($platform.HostName) 已上传 $file"
    }
}

Push-Location $PSScriptRoot
try {
    if ($BuildOnly) {
        New-ConsolePackage
        Write-Host "已生成 rocketmq-console:$number，部署文件位于 $PSScriptRoot/target"
        return
    }
    if (git status --porcelain) { throw '请先提交或暂存到 stash，确保发布内容与 HEAD 一致' }
    if (!$githubToken -and !$giteeToken) { throw '请配置至少一个平台的发布令牌' }
    $head = git rev-parse HEAD
    foreach ($p in $platforms) {
        if ([string]::IsNullOrWhiteSpace($p.Token)) { continue }
        $url = git remote get-url --push $p.Remote
        if ($url.TrimEnd('/') -notin @("https://$($p.HostName)/$repo.git","https://$($p.HostName)/$repo","git@$($p.HostName):$repo.git")) {
            throw "请核对 $($p.Remote) 远端仓库"
        }
        $refs = git ls-remote $p.Remote "refs/tags/$tag" "refs/tags/$tag^{}"
        if ($refs -and (@($refs)[-1] -split '\s+')[0] -ne $head) { throw "$tag 已指向其他提交" }
    }
    $localTag = git tag --list $tag
    if ($localTag -and (git rev-parse "$tag^{commit}") -ne $head) { throw "本地 $tag 指向其他提交" }
    $package = Join-Path $PSScriptRoot "target/releases/$tag"
    $stamp = Join-Path $package 'commit.txt'
    if (Test-Path $stamp) {
        if ((Get-Content $stamp) -ne $head) { throw '缓存的发布包属于其他提交' }
    } else {
        New-ConsolePackage
        New-Item -ItemType Directory -Force $package | Out-Null
        foreach ($file in $files) { Copy-Item -LiteralPath "target/$file" -Destination $package }
        $hashes = foreach ($file in $files) { (Get-FileHash -LiteralPath "$package/$file").Hash }
        Set-Content "$package/checksums.txt" $hashes
        Set-Content $stamp $head
    }
    $expected = @(Get-Content "$package/checksums.txt")
    for ($i=0; $i -lt $files.Count; $i++) {
        if ((Get-FileHash -LiteralPath "$package/$($files[$i])").Hash -ne $expected[$i]) {
            throw "本地发布附件已改变 $($files[$i])"
        }
    }
    $sha = (Get-FileHash "$package/$($files[0])").Hash
    if ((Get-Content "$package/SHA256SUMS" -Raw).Trim() -ne "$sha  $($files[0])") { throw '镜像校验失败' }
    if (!(Select-String -LiteralPath "$package/docker-compose.yml" -SimpleMatch "image: rocketmq-console:$number" -Quiet)) { throw '镜像版本不匹配' }
    if (!$localTag) { git tag $tag $head }
    $failed = @()
    foreach ($p in $platforms) {
        if ([string]::IsNullOrWhiteSpace($p.Token)) {
            Write-Warning "未配置发布令牌，跳过 $($p.HostName)"
            continue
        }
        try {
            git push $p.Remote "refs/tags/$tag"
            Publish-ConsolePackage $p
            Write-Host "https://$($p.HostName)/$repo/releases/tag/$tag"
        } catch {
            $failed += $p.HostName
            Write-Warning $_.Exception.Message
        }
    }
    if ($failed) { throw "发布未完成 $($failed -join ', ')" }
} finally {
    Pop-Location
}
