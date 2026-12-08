"""Run the test cases of one script and count the subtests that were entered."""
import runpy, sys, unittest
class Count(unittest.TextTestResult):
    entered = 0
    def addSubTest(self, test, subtest, err):
        Count.entered += 1
        super().addSubTest(test, subtest, err)
namespace = runpy.run_path(sys.argv[1], run_name='subcount')
suite = unittest.TestSuite(unittest.defaultTestLoader.loadTestsFromTestCase(v) for k, v in namespace.items()
                           if isinstance(v, type) and issubclass(v, unittest.TestCase) and v is not unittest.TestCase)
result = unittest.TextTestRunner(verbosity=2, resultclass=Count).run(suite)
print(f'subtests entered {Count.entered}, failures {len(result.failures)}, errors {len(result.errors)}, tests {result.testsRun}')
