package tuner

// SwapSizes are the swap file sizes the panel offers, in MB.
var SwapSizes = []int{512, 1024, 2048, 4096, 8192}

// SwapAdvice says how large a swap file suits a VPS without swap: the size
// to suggest and every size that fits its disk (0 and none when the disk is
// too full for any). Swap is a cushion for short peaks, so that the kernel
// does not kill MariaDB or an app; it does not replace RAM, so it grows much
// slower than the RAM does.
func SwapAdvice(memMB, freeMB int) (suggest int, sizes []int) {
	sizes = []int{}
	// Half of the free space stays free, and never less than 1 GB.
	limit := min(freeMB/2, freeMB-1024)
	for _, s := range SwapSizes {
		if s <= limit {
			sizes = append(sizes, s)
		}
	}
	if len(sizes) == 0 {
		return 0, sizes
	}
	want := 4096
	switch {
	case memMB <= 1100:
		want = 1024
	case memMB <= 8200:
		want = 2048
	}
	// Suggest no more than a fifth of the free disk, as the installer does.
	suggest = sizes[0]
	for _, s := range sizes {
		if s <= want && s <= freeMB/5 {
			suggest = s
		}
	}
	return suggest, sizes
}
