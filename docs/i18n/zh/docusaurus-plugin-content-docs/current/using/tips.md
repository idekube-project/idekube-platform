---
title: 使用技巧
---

## Microsoft 的 C/C++ 扩展（cpptools） {#microsofts-cc-extension-cpptools}

cpptools 扩展无法在 VS Code 的开源构建版本中使用。请从 [Microsoft 官方发布页](https://github.com/microsoft/vscode-cpptools/releases)下载匹配的 Linux `.vsix` 软件包，然后在扩展视图中选择**从 VSIX 安装**进行安装。

## 安装 `torch` 时内存不足 {#out-of-memory-when-installing-torch}

`pip` 在缓存 wheel 时可能因超出工作空间的内存上限而被终止。请在不使用缓存的情况下安装：

```shell
pip --no-cache-dir install torch
```

请参阅 [pytorch/pytorch#1022](https://github.com/pytorch/pytorch/issues/1022)。
