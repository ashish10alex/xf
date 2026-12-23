package diagnose

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ashish10alex/xf/internal/navigate"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

const graphYAML = `version: 0.2.0.dev0/google
semantic_model:
  - name: "shop"
    description: "nope is a word here too"
    entities:
      - name: "Customer"
        source: { ref: "dim_customers" }
        primary_key: "customer_id"
        fields:
          - customer_id
          - name: "country"
            expression: "UPPER(cuntry_code)"
      - name: Order
        source:
          ref:
            name: fct_orders
        primary_key: [order_id]
        fields: ["order_id", "nope"]
    relationships:
      - name: PlacedBy
        from: Order
        to: Customer
        from_columns: ["buyer"]
        to_columns: ["customer_id"]
    metrics:
      - name: revenue
        entity: Order
        expression: SUM(amount)
`

// Errors BigQuery gave for such statements, placed on what they name.
func TestDryRunFilePlacesGraphErrors(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "definitions", "graph.yaml")
	target := func(name string) project.Target { return project.Target{Database: "p", Schema: "d", Name: name} }
	customers, orders := target("dim_customers"), target("fct_orders")
	graph := target("dim_customers_graph") // a table's name begins it
	g := project.NewGraph([]*project.Action{{
		ID: graph.ID(), Target: graph, Kind: project.KindPropertyGraph, FileName: "definitions/graph.yaml",
		GraphBody: "NODE TABLES (\n" +
			"  `p.d.dim_customers` AS Customer KEY (customer_id) PROPERTIES (customer_id, UPPER(cuntry_code) AS country),\n" +
			"  `p.d.fct_orders` AS `Order` KEY (order_id) PROPERTIES (order_id, nope, MEASURE(SUM(amount)) AS revenue)\n" +
			")\nEDGE TABLES (\n" +
			"  `p.d.fct_orders` AS PlacedBy KEY (order_id) SOURCE KEY (order_id) REFERENCES `Order` (order_id) DESTINATION KEY (buyer) REFERENCES Customer (customer_id) NO PROPERTIES\n)",
		GraphTables: []project.GraphTable{{Name: "Customer", Source: customers}, {Name: "Order", Source: orders}, {Name: "PlacedBy", Edge: true, Source: orders}},
	}})
	src := []byte(graphYAML)
	for _, tt := range []struct {
		name, msg    string
		status       int
		line         int
		marks        string
		message, fix string
	}{
		{"an expression's column", "Unrecognized name: cuntry_code; Did you mean country_code? at [2:90]", 400, 11, "cuntry_code", "Unrecognized name: cuntry_code; Did you mean country_code?", "country_code"},
		{"a field", "Unrecognized name: nope at [3:71]", 400, 17, "nope", "Unrecognized name: nope", ""},
		{"a relationship's column", "Column 'buyer' not found in table 'p.d.fct_orders' at [6:118]", 400, 22, "buyer", "Column 'buyer' not found in table 'p.d.fct_orders'", ""},
		{"a metric, by position", "Columns are not supported in graph measure property expressions at [3:89]", 400, 27, "amount", "Columns are not supported in graph measure property expressions", ""},
		{"a table", "Not found: Table p:d.dim_customers was not found in location EU", 404, 6, "dim_customers", "Not found: Table p:d.dim_customers was not found in location EU", ""},
		{"a table by its long ref", "Not found: Table p:d.fct_orders was not found in location EU", 404, 15, "fct_orders", "Not found: Table p:d.fct_orders was not found in location EU", ""},
		{"nothing in the file: on the entity, with no fix", "Unrecognized name: zzz; Did you mean yyy? at [3:71]", 400, 12, "Order", "Unrecognized name: zzz; Did you mean yyy?", ""},
		{"no place", "Something else", 400, 0, "version", "Something else", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ds := DryRunFile(context.Background(), navigate.Project{Root: root, Graph: g}, file, src,
				func(context.Context, *project.Action, string) (*warehouse.Check, error) {
					return nil, &warehouse.APIError{Status: tt.status, Message: tt.msg}
				})
			if len(ds) != 1 {
				t.Fatalf("got %+v", ds)
			}
			d := ds[0]
			if marked := string(lineText(src, d.Line)[d.Start:d.End]); d.Severity != Error || d.Line != tt.line || marked != tt.marks {
				t.Errorf("marks %q on line %d, want %q on %d", marked, d.Line, tt.marks, tt.line)
			}
			if d.Message != tt.message || d.Fix != tt.fix {
				t.Errorf("message %q fix %q", d.Message, d.Fix)
			}
		})
	}
}
