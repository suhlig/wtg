+++
title = "Previewing and Auditing Operations"
description = "Preview and audit what wtg does with --dry-run and --summary."
weight = 70

[params]
nav_title = "Preview & Audit"
+++

`wtg` provides two global flags that work with any mutating command to help you understand and audit its actions.

## 1. Dry Run Preview (`--dry-run`)

Run any command with `--dry-run` to preview the exact plan without executing mutating operations:

{{< transcript id="preview-and-audit" step="1" >}}

## 2. Execution Summary (`--summary`)

Run a command with `--summary` to execute normally and print a complete log of all git commands, filesystem mutations, and helper calls:

{{< transcript id="preview-and-audit" step="2" >}}
