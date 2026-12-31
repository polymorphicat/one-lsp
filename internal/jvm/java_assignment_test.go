package jvm

import "testing"

const javaArrayAPI = `package api;
public class Arrays {
    public static void accept(byte data[]) {}
    public static void fill(byte matrix[][]) {}
    public static void choose(byte data[]) {}
    public static void choose(int value) {}
    public long timestamp;
    public Long optional;
    public int[] values;
    public int typeCodes[];
    public int codes()[] { return typeCodes; }
}`

const javaAssignmentOK = `package app;
import api.Arrays;
class Service {
    void test(Arrays fields, byte values[], byte nested[][], int n) {
        short small = 0;
        Long optional = null;
        long count = 0L;
        int scalar = 0, array[] = null;
        count = n;
        small = 127;
        array = null;
        fields.timestamp = 4;
        fields.optional = null;
        fields.typeCodes = null;
        fields.values = null;
        fields.typeCodes = fields.codes();
        optional = 4L;
        optional = null;
        Arrays.accept(null);
        Arrays.fill(null);
        Arrays.choose(null);
        Arrays.choose(1);
        Arrays.accept(values);
        Arrays.fill(nested);
    }
}`

const javaAssignmentBad = `package app;
import api.Arrays;
class Service {
    void test(Arrays fields, byte tiny, int n) {
        Long boxed = null;
        int scalar = 1, array[] = null;
        scalar = null;
        fields.timestamp = null;
        fields.optional = 3;
        boxed = n;
        tiny = -129;
        tiny = 128;
        if (null) {}
    }
}`

func TestJavaAssignmentTargets(t *testing.T) {
	idx := workspace(t, map[string]string{"file:///api/Arrays.java": javaArrayAPI})
	t.Run("accept arrays and boxed nulls", func(t *testing.T) {
		checkJavaProblems(t, idx, javaAssignmentOK)
	})
	t.Run("preserve primitives on reassignment", func(t *testing.T) {
		const src = javaAssignmentBad
		checkJavaProblems(t, idx, src,
			javaProblem{"jvm.assignment", pos(t, src, "scalar = |null")},
			javaProblem{"jvm.assignment", pos(t, src, "timestamp = |null")},
			javaProblem{"jvm.assignment", pos(t, src, "optional = |3")},
			javaProblem{"jvm.assignment", pos(t, src, "boxed = |n;")},
			javaProblem{"jvm.assignment", pos(t, src, "tiny = |-129")},
			javaProblem{"jvm.assignment", pos(t, src, "tiny = |128")},
			javaProblem{"jvm.condition", pos(t, src, "if |(null)")},
		)
	})
}
