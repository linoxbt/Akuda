"""big.py COLOUR TEXT LABEL [COLOUR TEXT LABEL]...: numbers 5 lines high, side by side."""
import sys
FONT = {"0": "### # # # # # # ###", "1": "##.  #   #   #  ###", "2": "###   # ### #   ###", "3": "###   # ###   # ###", "4": "# # # # ###   #   #",
        "5": "### #   ###   # ###", "6": "### #   ### # # ###", "7": "###   #   #   #   #", "8": "### # # ### # # ###", "9": "### # # ###   # ###",
        ".": "            #", "/": "  #   #  #  #   #  "}
def rows(c):
    f = FONT[c].replace(".", " ").ljust(20)
    r = [f[i * 4:i * 4 + 3] for i in range(5)]
    return [x[:1] for x in r] if c == "." else r
items = [sys.argv[i:i + 3] for i in range(1, len(sys.argv), 3)]
art = [[" ".join("".join("██" if p == "#" else "  " for p in rows(c)[y]) for c in text) for y in range(5)] for _, text, _ in items]
wide = [max(len(a[0]), len(label)) + 3 for a, (_, _, label) in zip(art, items)]
for y in range(5): print(("    " + "".join(f"\033[{c}m{a[y]:<{w}}\033[0m" for a, w, (c, _, _) in zip(art, wide, items))))
print("\n    " + "".join(f"\033[1m{label:<{w}}\033[0m" for w, (_, _, label) in zip(wide, items)))
