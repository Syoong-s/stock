package model

import "math"

// node is a depth-limited, three-output regression tree. Missing children
// denote a leaf containing a regularized logit update.
type node struct {
	feature     int
	split       float64
	step        Prob
	left, right *node
}

// predict applies the same standardized cut points used in training.
func (n *node) predict(x vector) Prob {
	for n.left != nil {
		if x[n.feature] < n.split {
			n = n.left
		} else {
			n = n.right
		}
	}
	return n.step
}

// strength is the shrinkage-regularized reduction in squared residual loss.
func strength(sum Prob, n int) float64 {
	return (sum[0]*sum[0] + sum[1]*sum[1] + sum[2]*sum[2]) / (float64(n) + 12)
}

// grow uses histogram splits on standardized inputs. Its fixed memory and
// depth make per-ticker refits inexpensive even without a GPU.
func grow(rows []sample, residual []Prob, indices []int, depth, minLeaf int) *node {
	var total Prob
	for _, i := range indices {
		for c, r := range residual[i] {
			total[c] += r
		}
	}
	tree := &node{}
	for c, v := range total {
		tree.step[c] = 0.35 * v / (float64(len(indices)) + 12)
	}
	if depth == 0 || len(indices) < minLeaf*2 {
		return tree
	}
	cuts := [5]float64{-1.2, -0.5, 0, 0.5, 1.2}
	best := strength(total, len(indices)) + 0.01
	chosen := false
	for k := range dimensions {
		var bins [6]Prob
		var count [6]int
		for _, i := range indices {
			b := 0
			for b < len(cuts) && rows[i].x[k] >= cuts[b] {
				b++
			}
			count[b]++
			for c, r := range residual[i] {
				bins[b][c] += r
			}
		}
		leftN := 0
		var left, right Prob
		for j, cut := range cuts {
			leftN += count[j]
			for c := range left {
				left[c] += bins[j][c]
				right[c] = total[c] - left[c]
			}
			if leftN < minLeaf || len(indices)-leftN < minLeaf {
				continue
			}
			score := strength(left, leftN) + strength(right, len(indices)-leftN)
			if score > best {
				best = score
				chosen = true
				tree.feature = k
				tree.split = cut
			}
		}
	}
	if !chosen {
		return tree
	}
	l, r := []int{}, []int{}
	for _, i := range indices {
		if rows[i].x[tree.feature] < tree.split {
			l = append(l, i)
		} else {
			r = append(r, i)
		}
	}
	tree.left = grow(rows, residual, l, depth-1, minLeaf)
	tree.right = grow(rows, residual, r, depth-1, minLeaf)
	return tree
}

// boost fits shallow trees to multinomial negative gradients. Initial logits
// are smoothed sample frequencies, and the model has no access to AI fields.
func (l *learner) boost() {
	n := len(l.rows)
	scores := make([]Prob, n)
	indices := make([]int, n)
	residual := make([]Prob, n)
	for c, v := range l.prior {
		l.start[c] = math.Log(v)
	}
	for i := range scores {
		scores[i] = l.start
		indices[i] = i
	}
	for range 22 {
		for i, s := range l.rows {
			p := normalize(scores[i])
			for c := range p {
				residual[i][c] = -p[c]
			}
			residual[i][s.y]++
		}
		tree := grow(l.rows, residual, indices, 2, max(15, n/18))
		l.trees = append(l.trees, tree)
		for i, s := range l.rows {
			step := tree.predict(s.x)
			for c := range step {
				scores[i][c] += step[c]
			}
		}
	}
}

// boosted returns the ensemble's nonlinear interaction estimate.
func (l *learner) boosted(x vector) Prob {
	z := l.start
	for _, tree := range l.trees {
		step := tree.predict(x)
		for c := range step {
			z[c] += step[c]
		}
	}
	return normalize(z)
}
