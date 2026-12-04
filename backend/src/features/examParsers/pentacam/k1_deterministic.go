package pentacam

import "context"

func readPentacamK1Deterministic(
	ctx context.Context,
	page []byte,
) (float64, bool) {
	return readPentacamAdaptiveNumber(
		ctx,
		page,
		pentacamAdaptiveSpec{
			RequireDecimal: true,
			MinValue:       20,
			MaxValue:       80,
			Thresholds:     []uint8{150, 160, 170, 180, 190},
			Crops: []pentacamAdaptiveCrop{
				{X: 535, Y: 1270, W: 180, H: 70},
				{X: 540, Y: 1275, W: 150, H: 60},
				{X: 520, Y: 1255, W: 220, H: 100},
			},
		},
	)
}
