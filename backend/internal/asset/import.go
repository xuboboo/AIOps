package asset

import (
	"encoding/csv"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"strconv"
	"strings"
)

var columns = []string{"name", "address", "network", "port", "environment", "subtype", "region", "tags"}

func csvSafe(v string) string {
	if strings.ContainsAny(v[:min(len(v), 1)], "@=+-\t\n\r") {
		return "'" + v
	}
	return v
}
func importRoutes(s *Server) {
	s.API("GET", "servers/export", "server.export", func(r *Request) any {
		var b strings.Builder
		w := csv.NewWriter(&b)
		Must(w.Write(columns))
		for _, v := range matching(r, []string{"server"}) {
			a := As[Asset](v.Data)
			line := []string{v.Name, a.Address, a.Network, strconv.Itoa(a.Port), a.Environment, a.Subtype, a.Region, strings.Join(a.Tags, "|")}
			for i, v := range line {
				line[i] = csvSafe(v)
			}
			Must(w.Write(line))
		}
		w.Flush()
		Must(w.Error())
		return M{"csv": b.String()}
	})
	s.API("POST", "servers/import", "server.import", func(r *Request) any {
		var in struct {
			CSV   string
			Group string `json:"group_id"`
		}
		r.Bind(&in)
		r.CanCreate("server", in.Group)
		rd := csv.NewReader(strings.NewReader(strings.TrimPrefix(in.CSV, "\ufeff")))
		rd.FieldsPerRecord = len(columns)
		lines, err := rd.ReadAll()
		Require(err == nil && len(lines) > 1 && len(lines) <= 101 && strings.Join(lines[0], ",") == strings.Join(columns, ","), "CSV 表头不符合模板或超过 100 行")
		data := []Asset{}
		keys := []string{}
		duplicates := []int{}
		seen := map[string]bool{}
		r.Exec("SELECT pg_advisory_xact_lock(hashtextextended('server-import',0))")
		for i, line := range lines[1:] {
			port, err := strconv.Atoi(line[3])
			Require(err == nil && port > 0, "端口无效")
			v := Asset{Name: line[0], Address: line[1], Network: line[2], Port: port, Environment: line[4], Subtype: line[5], Region: line[6], Group: in.Group}
			if line[7] != "" {
				v.Tags = strings.Split(line[7], "|")
			}
			key := v.validate(r, "server")
			if seen[key] || r.Exists("SELECT 1 FROM records WHERE kind='server' AND natural_key=$1 AND deleted_at IS NULL", key) {
				duplicates = append(duplicates, i+2)
				continue
			}
			seen[key] = true
			keys = append(keys, key)
			data = append(data, v)
		}
		ids := []string{}
		for i, v := range data {
			ids = append(ids, r.Create("server", v.Name, in.Group, keys[i], v.State, v.data()).ID)
		}
		return M{"created": len(ids), "ids": ids, "duplicates": duplicates}
	})
}
