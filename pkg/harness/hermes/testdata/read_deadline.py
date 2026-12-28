"""Run the deadline case of a file read on the real bridge. The Go test writes
the fixture into the sandbox and passes its directory. The script prints the
line of the deadline case and READ_DEADLINE_OK at the end."""
import sys

from hermes_cli.plugins import discover_plugins
discover_plugins()
from tools.file_tools import _get_file_ops

ops = _get_file_ops("read-deadline")
root = sys.argv[1]
# A deadline ends the call of Hermes. The plugin must cancel the stream; the
# bridge then records the call as canceled. The deadline is 0.1 s: one third
# of the factor of the plugin, so that the text of the timeout is exact.
ops.env.timeout = 1 / 30
try:
    ops._file("read", f"{root}/64-mib.txt")
except RuntimeError as error:
    print(f"DEADLINE {error}")
else:
    print("DEADLINE none")
print("READ_DEADLINE_OK")
