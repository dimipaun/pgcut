package pg

import (
	"slices"
	"testing"
)

const dumpA = `--
-- PostgreSQL database dump
--
\restrict abc
SET statement_timeout = 0;
SELECT pg_catalog.set_config('search_path', '', false);

--
-- Name: f(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.f() RETURNS integer
    LANGUAGE plpgsql
    AS $$
BEGIN
  -- a comment
  RETURN 1;
END;
$$;

SET default_table_access_method = heap;

--
-- Name: t; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.t (
    id integer NOT NULL,
    name text
);
`

// The same schema, with the column added later (so it is last) and objects in another order.
const dumpB = `\restrict xyz
--
-- Name: t; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.t (
    name text,
    id integer NOT NULL
);

--
-- Name: f(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.f() RETURNS integer
    LANGUAGE plpgsql
    AS $$
BEGIN
  RETURN 1;
END;
$$;
`

func TestNormalizeIgnoresOrderAndNoise(t *testing.T) {
	a, b := Normalize(dumpA), Normalize(dumpB)
	if len(a) != 2 {
		t.Fatalf("want 2 objects, got %d: %q", len(a), a)
	}
	if !slices.Equal(a, b) {
		t.Errorf("want equal:\n%q\n%q", a, b)
	}
}

func TestCompareFindsDifferences(t *testing.T) {
	onlyA, onlyB := Compare([]string{"a", "b", "d"}, []string{"b", "c", "d", "e"})
	if !slices.Equal(onlyA, []string{"a"}) || !slices.Equal(onlyB, []string{"c", "e"}) {
		t.Errorf("onlyA=%q onlyB=%q", onlyA, onlyB)
	}
}
