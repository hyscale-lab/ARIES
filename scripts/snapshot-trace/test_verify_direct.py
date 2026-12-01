"""Local controls for the direct Freight verifier copy (verify_direct.py)."""
import re
import unittest

import verify_direct

CLONE3 = (
    b'clone3({flags=CLONE_VM|CLONE_FS|CLONE_FILES|CLONE_SIGHAND|CLONE_THREAD|CLONE_SYSVSEM|CLONE_SETTLS|'
    b'CLONE_PARENT_SETTID|CLONE_CHILD_CLEARTID, child_tid=0x7f98f5608990, parent_tid=0x7f98f5608990,'
    b' exit_signal=0, stack=0x7f98f4e08000, stack_size=0x7fff40, tls=0x7f98f56086c0} => {parent_tid=[375]}, 88)'
    b' = 375')
GETSOCKNAME = (b'getsockname(3<TCP:[19283123]>, {sa_family=AF_INET, sin_port=htons(42221), '
               b'sin_addr=inet_addr("127.0.0.1")}, [128 => 16]) = 0')


def start_of(body):
    return re.match(rb'[a-zA-Z0-9_]+\(', body).end()


class ArrowTest(unittest.TestCase):
    def test_real_arrow_rows_complete(self):
        for row in (CLONE3, GETSOCKNAME):
            self.assertTrue(verify_direct.complete_call(row, start_of(row)), row)

    def test_unfinished_resumed_pair_with_an_arrow_joins(self):
        unfinished = b' <unfinished ...>'
        for cut in (GETSOCKNAME.index(b'{sa_family'), GETSOCKNAME.index(b'16])')):
            entry = GETSOCKNAME[:cut] + unfinished
            # The entry is still open: the cut may fall right after the arrow.
            self.assertIsNone(verify_direct.delimiter_end(entry.removesuffix(unfinished), start_of(entry),
                                                          arguments=True), entry)
            resumed = re.fullmatch(rb'<\.\.\. getsockname resumed>(.*)', b'<... getsockname resumed>' +
                                   GETSOCKNAME[cut:])
            self.assertTrue(verify_direct.complete_call(entry.removesuffix(unfinished) + resumed[1], start_of(entry)),
                            entry)

    def test_arrow_does_not_relax_delimiters_or_its_own_position(self):
        bad = (
            (GETSOCKNAME.replace(b'[128 => 16])', b'[128 => 16)'), 'Unbalanced syscall delimiters'),
            (GETSOCKNAME.replace(b'[128 => 16]', b'[ => 16]'), 'Malformed syscall delimiter'),
            (GETSOCKNAME.replace(b'[128 => 16]', b'[128 => ]'), 'Malformed syscall delimiter'),
            (GETSOCKNAME.replace(b'[128 => 16]', b'[128 => => 16]'), 'Malformed syscall delimiter'),
            (CLONE3.replace(b'} => {', b'} => '), 'Unbalanced syscall delimiters'),
        )
        for row, reason in bad:
            with self.assertRaisesRegex(ValueError, reason):
                verify_direct.complete_call(row, start_of(row)), row


if __name__ == '__main__':
    unittest.main()
