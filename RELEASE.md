# 发版检查清单

> **一条铁律：`./scripts/preflight.sh` 不通过，绝不打 tag。**
> 打了失败 tag 会白白消耗一次 macOS runner（约 2 分钟），还要删 tag 重来。

## 一键自检

```bash
./scripts/preflight.sh
```

它会检查：

| # | 检查项 | 说明 |
|---|---|---|
| 1 | 工作区干净 | 有未提交改动就停 |
| 2 | 版本一致性 | Info.plist 与 README 头一致，且与上个 tag 不同 |
| 3 | 编译 | 能编过 |
| 4 | CHANGELOG | 有当前版本的条目 |
| 5 | 实验开关 | `bypassVirtualFilter` 必须是 `false` |

## 发版步骤

1. **`bump` 版本号**（`Resources/Info.plist` + `README.md` 头部 + `CHANGELOG.md`）
2. **跑 `./scripts/preflight.sh`**，必须全绿
3. **本地装上跑一遍**（`./scripts/install.sh`），肉眼确认界面正常
4. **commit + push**
5. **打 tag + push tag**
6. 等 CI，确认 Release 产物齐全

## 踩过的坑

- **`$VAR` 紧贴中文会出事**：`"$PLIST_VER，README..."` 里的中文逗号被 shell 当成变量名的一部分，
  `set -u` 下直接报 unbound variable，CI 挂掉。**变量一律写成 `${VAR}`。**
- **改了 UI 先 `node --check ui/app.js`**（win），语法错会让整个界面白屏。
- **删 tag 重打**：`git tag -d vX.Y.Z && git push origin :refs/tags/vX.Y.Z`，再重新打。

---

## 一次性的检讨（2026-12-10）

v1.0.3 第一次打 tag 时，`check-readme.sh` 因为「`$PLIST_VER` 紧贴中文逗号」在 `set -u` 下挂掉，
白白消耗了一次 macOS runner（约 2 分钟），然后删 tag 重打，又跑了一次。

**GitHub 的免费额度是公共资源，浪费一次就少一次。**
所以有了 `preflight.sh`：**它不通过，绝不打 tag。**

（这段只写一次，以后不再念叨。）
