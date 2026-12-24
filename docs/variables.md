# Variables

`mani` supports setting variables for both projects and tasks. Variables can be either strings or commands (encapsulated by $()) that will be evaluated once for each task.

```yaml
projects:
  pinto:
    path: pinto
    url: https://github.com/alajmo/pinto.git
    env:
      foo: bar

tasks:
  ping:
    cmd: |
      echo "$msg"
      echo "$date"
      echo "$foo"
    env:
      msg: text
      date: $(date)
```

The value of a command is what it writes to stdout. Its stderr is shown only if the command fails; add `2>&1` to the command to make it part of the value.

## Pass Variables from CLI

To pass variables from the command line, provide them as arguments. For example:

```bash
mani run ping msg=hello option=123
```

The variables `msg` and `option` will then be available for use within the task: `msg` overrides the task's own `msg`, and `option` is new.

With shell completion (`mani completion bash|zsh|fish|powershell`), `mani run ping <TAB>` suggests the variables of the task, `msg=` and `date=`, with the values the task gives them.
