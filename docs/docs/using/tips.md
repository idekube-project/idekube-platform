---
title: Tips
---

## Microsoft's C/C++ extension (cpptools)

The cpptools extension is not available in open-source builds of VS Code. Download the matching Linux `.vsix` package from the [official Microsoft releases](https://github.com/microsoft/vscode-cpptools/releases), then install it from the Extensions view with **Install from VSIX**.

## Out of memory when installing `torch`

`pip` can be killed for exceeding the workspace's memory limit while it caches the wheel. Install without the cache:

```shell
pip --no-cache-dir install torch
```

See [pytorch/pytorch#1022](https://github.com/pytorch/pytorch/issues/1022).
