//go:build ignore

// 生成 Sight Browse 应用图标 PNG（1024x1024），供 iconutil / Windows 安装器使用。
// 运行: go run packaging/genicon.go packaging/icon.png
package main

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

const size = 1024

func blend(dst color.RGBA, src color.RGBA, a float64) color.RGBA {
	a = math.Max(0, math.Min(1, a))
	return color.RGBA{
		uint8(float64(dst.R)*(1-a) + float64(src.R)*a),
		uint8(float64(dst.G)*(1-a) + float64(src.G)*a),
		uint8(float64(dst.B)*(1-a) + float64(src.B)*a),
		255,
	}
}

func inRoundRect(x, y, x0, y0, x1, y1, r float64) bool {
	if x < x0 || x > x1 || y < y0 || y > y1 {
		return false
	}
	cx, cy := x0+r, y0+r
	if x < cx && y < cy {
		return math.Hypot(x-cx, y-cy) <= r
	}
	cx = x1 - r
	if x > cx && y < cy {
		return math.Hypot(x-cx, y-cy) <= r
	}
	cy = y1 - r
	if x < x0+r && y > cy {
		return math.Hypot(x-(x0+r), y-cy) <= r
	}
	if x > cx && y > cy {
		return math.Hypot(x-cx, y-cy) <= r
	}
	return true
}

func inCircle(x, y, cx, cy, r float64) bool {
	return math.Hypot(x-cx, y-cy) <= r
}

// 点在三角形内（重心坐标）
func inTri(x, y, ax, ay, bx, by, cx, cy float64) bool {
	d := (by-cy)*(ax-cx) + (cx-bx)*(ay-cy)
	if math.Abs(d) < 1e-9 {
		return false
	}
	u := ((by-cy)*(x-cx) + (cx-bx)*(y-cy)) / d
	v := ((cy-ay)*(x-cx) + (ax-cx)*(y-cy)) / d
	return u >= 0 && v >= 0 && u+v <= 1
}

func main() {
	out := "icon.png"
	if len(os.Args) > 1 {
		out = os.Args[1]
	}
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	bgTop := color.RGBA{11, 15, 20, 255}
	bgBot := color.RGBA{18, 30, 44, 255}
	accent := color.RGBA{34, 211, 238, 255}
	blue := color.RGBA{59, 130, 246, 255}
	white := color.RGBA{236, 248, 252, 255}

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			t := fy / size
			c := blend(bgTop, bgBot, t)
			// 背景圆角方块渐变高光
			if inRoundRect(fx, fy, 40, 40, 984, 984, 216) {
				c = blend(c, color.RGBA{22, 48, 66, 255}, 0.55*(1-t))
				// 浏览器窗口外框
				if inRoundRect(fx, fy, 150, 210, 874, 814, 56) &&
					!inRoundRect(fx, fy, 182, 242, 842, 782, 36) {
					c = blend(c, accent, 0.9)
				}
				// 顶部标签栏分隔线
				if fx >= 182 && fx <= 842 && fy >= 320 && fy <= 328 {
					c = blend(c, accent, 0.45)
				}
				// 三个窗口圆点
				for i, cx := range []float64{236, 286, 336} {
					cc := accent
					if i == 0 {
						cc = color.RGBA{251, 113, 133, 255}
					} else if i == 1 {
						cc = color.RGBA{251, 191, 36, 255}
					}
					if inCircle(fx, fy, cx, 281, 13) {
						c = blend(c, cc, 1)
					}
				}
				// 中央「视线」：青蓝圆 + 白色指针箭头
				if inCircle(fx, fy, 512, 560, 150) {
					c = blend(c, blue, 0.92)
				}
				if inCircle(fx, fy, 512, 560, 96) {
					c = blend(c, accent, 0.95)
				}
				if inCircle(fx, fy, 512, 560, 44) {
					c = blend(c, bgTop, 0.95)
				}
				// 指针箭头（指向右下，表示 Agent 控制）
				if inTri(fx, fy, 610, 606, 610, 742, 672, 680) ||
					inTri(fx, fy, 610, 606, 672, 680, 706, 738) ||
					inTri(fx, fy, 610, 606, 706, 738, 644, 664) {
					c = blend(c, white, 1)
				}
			}
			img.SetRGBA(x, y, c)
		}
	}
	f, err := os.Create(out)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		panic(err)
	}
}
