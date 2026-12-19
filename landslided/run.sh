#!/bin/sh
set -eu

app_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
unset LD_LIBRARY_PATH

pinmux=${LANDSLIDED_PINMUX-A18/UART1_RX}
if [ -n "$pinmux" ]; then
    duo-pinmux -w "$pinmux"
fi

export PYTHONPATH="$app_dir:$app_dir/vendor${PYTHONPATH:+:$PYTHONPATH}"
exec "${LANDSLIDED_PYTHON:-python3}" -m landslided --config "$app_dir/config.toml" "$@"
