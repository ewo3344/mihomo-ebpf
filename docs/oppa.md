# oppa 出站协议说明

## 这个仓库是什么

本仓库是 [liuran001/mihomo](https://github.com/liuran001/mihomo) 的 **Alpha 分支**（基于 smart 内核并合入 eBPF 透明入站）的自定义改版，在此基础上新增了 `oppa` 出站协议。

`oppa` 协议实现移植自 `llyufenggotest/Clash.Meta-custom`（GPL-3.0 许可）。

## 协议概述

oppa 是一个极简的自定义代理协议：

1. 客户端先与服务器建立 TCP 连接。
2. 在该 TCP 连接上进行 TLS 握手（TLS 配置见下方 `sni`、`skip-cert-verify` 等字段）。
3. TLS 建立后，在 TLS 连接内**明文**发送：
   - token：即配置中的 `password`，长度 1-4096 字节；
   - 1 字节命令：`0x01` 表示 TCP，`0x02` 表示 UDP；
   - SOCKS5 风格目标地址：`0x01` = IPv4，`0x03` = 域名，`0x04` = IPv6，后接 2 字节大端端口（域名格式为 1 字节长度 + 域名字符串）。
4. 对于 TCP，握手完成后直接在连接上收发数据。
5. 对于 UDP，握手完成后以「2 字节大端长度 + 源地址 + 目标地址 + payload」为帧格式收发数据报。

注意：除 TLS 外，协议**没有额外的加密或认证**机制，token 也是明文发送的。

## 配置字段

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `name` | string | 出站名称 |
| `server` | string | 服务器地址 |
| `port` | int | 服务器端口（1-65535） |
| `password` | string | 令牌（token），1-4096 个 UTF-8 字节 |
| `sni` | string | TLS SNI，缺省等于 `server` |
| `skip-cert-verify` | bool | 是否跳过 TLS 证书校验，默认 `false` |
| `name-cert-verify` | string | 证书名称校验（NameCertVerify） |
| `fingerprint` | string | 证书指纹 |
| `udp` | bool | 是否启用 UDP，默认 `false` |
| `pre-connect` | int | 预连接数；**目前仅为保留字段，未生效** |

## 最小配置示例

```yaml
proxies:
  - name: oppa-demo
    type: oppa
    server: example.com
    port: 443
    password: "your-placeholder-password"
    sni: example.com
    skip-cert-verify: false
    udp: true
```

> 请将 `server`、`port`、`password` 等替换为你自己的实际值，不要提交任何真实节点信息。

## 构建

需要 Go 1.26+。

Linux：

```bash
go build -tags "with_gvisor with_ebpf" -o mihomo .
```

Android arm64 eBPF 内核（用于 mihomo-ebpf Magisk 模块）：

```bash
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build -tags "with_gvisor with_ebpf" -o mihomo-android-arm64-ebpf .
```

> Makefile 中的同名目标写的是 `CGO_ENABLED=1`，那需要 Android NDK；如果不是必须，使用 `CGO_ENABLED=0` 即可。

## 测试

```bash
go test ./transport/oppa/...
go test ./adapter -run TestParseOppaProxy -v
```

## 安全提醒

- 参考实现中节点普遍使用 `skip-cert-verify: true`，且所有节点共用同一个 `password`，TLS 也不校验证书，存在中间人攻击风险。
- oppa 协议没有端到端加密，token 与流量在 TLS 之外均无额外保护。
- 请不要使用 oppa 节点登录重要账号或传输敏感信息。
