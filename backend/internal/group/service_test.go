package group

import "testing"

func TestComputeQuota(t *testing.T) {
	t.Parallel()

	q1 := computeQuota(3, 1)
	if q1.Remaining != 2 || !q1.CanCreate {
		t.Fatalf("expected remaining=2 canCreate=true, got %+v", q1)
	}

	qFull := computeQuota(3, 3)
	if qFull.Remaining != 0 || qFull.CanCreate {
		t.Fatalf("expected remaining=0 canCreate=false, got %+v", qFull)
	}

	qDisabled := computeQuota(0, 0)
	if qDisabled.Remaining != 0 || qDisabled.CanCreate {
		t.Fatalf("expected disabled quota canCreate=false, got %+v", qDisabled)
	}

	qOver := computeQuota(2, 5)
	if qOver.Remaining != 0 || qOver.CanCreate {
		t.Fatalf("expected clamped remaining=0, got %+v", qOver)
	}
}
