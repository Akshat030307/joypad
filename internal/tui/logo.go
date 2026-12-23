package tui

import "strings"

// The name in pixels, drawn with the same square pixels as the cartridges.
var letters = strings.Fields(`
	...##  .###.  ##.##  ####.  .###.  ####.
	...##  ##.##  ##.##  ##.##  ##.##  ##.##
	...##  ##.##  ##.##  ##.##  ##.##  ##.##
	...##  ##.##  .###.  ####.  #####  ##.##
	##.##  ##.##  ..#..  ##...  ##.##  ##.##
	.###.  .###.  .##..  ##...  ##.##  ####.`)

const (
	logoLetters = 6
	logoW       = 35 // cells
	logoH       = 4
)

// drawLogo paints the name with its top left corner at cell x, y.
func drawLogo(c *canvas, x, y int, dark bool) {
	top, bottom, side := hex("#ffd9b8"), hex("#f08a50"), hex("#70422c")
	if !dark {
		top, bottom, side = hex("#d9741f"), hex("#963f02"), hex("#e8c3a4")
	}
	const rows = 6
	for i := range logoLetters {
		for r := range rows {
			line := letters[r*logoLetters+i]
			for k, p := range line {
				if p != '#' {
					continue
				}
				c.set(x+k, y*2+r, mix(top, bottom, float64(r)/(rows-1)))
				if r == rows-1 || letters[(r+1)*logoLetters+i][k] != '#' {
					c.set(x+k, y*2+r+1, side) // the edge below, seen from above
				}
			}
		}
		x += len(letters[i]) + 1
	}
}
