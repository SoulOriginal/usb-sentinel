// SPDX-License-Identifier: GPL-2.0-or-later
.pragma library

// Keyed, in-place update of a ListModel: remove what vanished, move what
// moved, insert what is new and setProperty only the roles that changed.
// Delegates of unchanged rows are kept, so expanded rows stay expanded and
// focus and scroll position survive a snapshot.
//
// lm: the ListModel. mirror: a plain JS array that mirrors lm (owned by the
// caller, starts empty, never touched elsewhere). items: the wanted rows,
// each with a unique string `key`. roles: [roleName, itemField] pairs.
function sync(lm, mirror, items, roles) {
    var wanted = {}
    var i, j
    for (i = 0; i < items.length; i++) wanted[items[i].key] = true
    for (i = mirror.length - 1; i >= 0; i--) {
        if (wanted[mirror[i].key] !== true) {
            lm.remove(i)
            mirror.splice(i, 1)
        }
    }
    for (i = 0; i < items.length; i++) {
        var it = items[i]
        if (i < mirror.length && mirror[i].key === it.key) {
            update(lm, mirror[i], i, it, roles)
            continue
        }
        var from = -1
        for (j = i + 1; j < mirror.length; j++) {
            if (mirror[j].key === it.key) {
                from = j
                break
            }
        }
        if (from >= 0) {
            lm.move(from, i, 1)
            mirror.splice(i, 0, mirror.splice(from, 1)[0])
            update(lm, mirror[i], i, it, roles)
        } else {
            var row = {key: it.key}
            for (j = 0; j < roles.length; j++) row[roles[j][0]] = it[roles[j][1]]
            lm.insert(i, row)
            var copy = {key: it.key}
            for (j = 0; j < roles.length; j++) copy[roles[j][0]] = it[roles[j][1]]
            mirror.splice(i, 0, copy)
        }
    }
}

function update(lm, m, i, it, roles) {
    for (var r = 0; r < roles.length; r++) {
        var name = roles[r][0]
        var v = it[roles[r][1]]
        if (m[name] !== v) {
            lm.setProperty(i, name, v)
            m[name] = v
        }
    }
}
