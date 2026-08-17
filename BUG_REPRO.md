# Bug Reproduction

## 包的性质

当前 test_model_fix 保存的是被测模型修复后的结果源码，不是初始含 Bug 源码。要复现原始缺陷，必须检出下面固定的 parent SHA；不要在当前修复结果源码上期待重新出现修复前失败。生成系统使用的可信验证补丁和完整验证日志仅在本地留存，不提交到结果分支。

## 问题现象

火情在响应截止时刻仍处于待处理状态时，后台扫描没有将其记为超时关闭，必须等到下一次时钟推进后才会处理。请调查这个截止边界异常，给出准确根因和实际证据，先不要修改代码。

## 含 Bug 版本

- 仓库：vance1028/emberline-08
- 仓库地址：https://github.com/vance1028/emberline-08.git
- parent SHA：00db2646725f799d46da6293196bb3d69bfde0ab

## 复现步骤

```bash
git clone -- https://github.com/vance1028/emberline-08.git bug-repro
cd bug-repro
git checkout --detach 00db2646725f799d46da6293196bb3d69bfde0ab
go test ./internal/dispatch -run TestMarkOverdueFireEvents_AtExactDeadline -count=1 -v
```

## 双架构完整错误信息

### linux/amd64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./internal/dispatch -run TestMarkOverdueFireEvents_AtExactDeadline -count=1 -v
=== RUN   TestMarkOverdueFireEvents_AtExactDeadline
    service_test.go:416: breached = [], want [evt-1767254400000000000-1] at exact deadline
--- FAIL: TestMarkOverdueFireEvents_AtExactDeadline (0.00s)
FAIL
FAIL	github.com/hualong/dispatch/internal/dispatch	0.002s
FAIL

```

stderr：

```text
(empty)
```

### linux/arm64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./internal/dispatch -run TestMarkOverdueFireEvents_AtExactDeadline -count=1 -v
=== RUN   TestMarkOverdueFireEvents_AtExactDeadline
    service_test.go:416: breached = [], want [evt-1767254400000000000-1] at exact deadline
--- FAIL: TestMarkOverdueFireEvents_AtExactDeadline (0.01s)
FAIL
FAIL	github.com/hualong/dispatch/internal/dispatch	0.197s
FAIL

```

stderr：

```text
(empty)
```

## 通过条件

准确定位火情截止时刻未被判定超时的 Go 文件、具体符号和完整扫描因果机制，并用定向复现证据支持；调查结束时目标仓库保持零改动。
