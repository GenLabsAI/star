---
title: Getting Started
summary: Go from zero to your first prompt in about two minutes.
description: Install Star, choose a model, send your first prompt, and connect your own provider in about two minutes.
tags: getting-started, setup, models, providers, terminal
---

Install [Star](/installation) first, then run `star` from a new terminal.

## 1. Pick a model

Run `star` and the model picker shows up on the first launch when no provider
is ready. Choose a provider and follow the steps to sign in or paste its API
key. You can press <kbd>ctrl+l</kbd> any time to bring the picker back.

![The first-run model picker](/img/firsttime-model-select.png)

Star works with many providers, including Hyper, Anthropic, OpenAI, Gemini and
OpenRouter. Keys already present in your environment are detected
automatically, so you may not be asked to paste one.

If the current folder has not been initialized, Star also asks whether to
initialize the project and write its context file.

## 2. Say hello

Type a prompt and hit <kbd>enter</kbd>. At the bottom of the screen is your
prompt box — and if you'd rather write a longer message in your editor of
choice, <kbd>ctrl+o</kbd> opens it in `$EDITOR`.

![Star doing its thing](/img/main-page.png)

Let's have Star build something. A small CLI that uses
[Lip Gloss](http://github.com/charmbracelet/lipgloss) and gives you random
facts about pigeons:

```md
Let's design a small CLI in Go with lipgloss that has some neat facts
on pigeons and then renders a random one whenever the CLI is ran
```

### Permission

Star never stops to ask before running a tool call. A tool call runs unless a
permission hook refuses it. See [Permissions](/configuration/permissions) to
write a hook, or to allow and block specific tools and commands.

The `bash` tool blocks a small set of dangerous commands (`curl`, `ssh`,
`sudo`, …) without asking. Star parses the command to decide, so the block
applies only when the whole command is provably dangerous: a wrapper, a
pipeline, or an argument that changes state still names the command and is
refused. Sysadmin and yeehaw mode skip the block list.

### Queue it up

Star busy? No problem — write out your message and hit <kbd>enter</kbd> and
it goes into a queue, sent to Star whenever it becomes free next:

```md
Can you make sure you use some gorgeous #0BC161 in the CLI?
It matches the plumage of some pigeons :)
```

![Queued messages](/img/queued.png)

## Bring your own provider

1. Press <kbd>ctrl+l</kbd> to open the model picker.
2. Choose the provider of your choice.
3. Paste your API key.

You can also set the key in your config, for example:

<code-group>

```bash title="crushrc"
export ANTHROPIC_API_KEY="sk-ant-..."
```

```json title="crush.json"
{
  "env": {
    "ANTHROPIC_API_KEY": "sk-ant-..."
  }
}
```

</code-group>

See [Providers](/providers) for the full story, including
[local models](/providers/local) and [custom providers](/providers/custom).

## Star Desktop

On first run Star also wires itself into Star Desktop and tries to install
Star Desktop in the background. Existing releases publish only `star` and
`star-core`, so there is no Star Desktop installer to download yet. To remove
an old app and install Star Desktop today, follow
[Star Desktop: start clean on Windows](/star-desktop-clean-install).
