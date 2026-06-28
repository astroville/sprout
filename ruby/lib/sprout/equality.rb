# frozen_string_literal: true

require "bigdecimal"

module Sprout
  # Equality realizes format.md §6 value-based change-detection equality.
  #
  # The central hazard of the Ruby port: Psych types YAML `1300` as Integer and
  # `1300.00` / `1.3e3` as Float, while a DB driver may return a DECIMAL column as
  # BigDecimal, a numeric String, an Integer, or a Float. Every numeric is
  # canonicalized to BigDecimal and compared by VALUE (`==` / `<=>`), NEVER via
  # Float#==. This is the only correct way to make `1300 == 1300.00 == 1.3e3`.
  module Equality
    module_function

    # value_equal? implements format.md §6.1 for a (old, new) pair:
    #
    #   1. both nil                  -> equal (no change)
    #   2. exactly one nil           -> change
    #   3. both numeric              -> equal iff BigDecimal values are equal
    #   4. exactly one numeric       -> never equal (no numeric/string coercion)
    #   5. both strings              -> exact String#== (code-point-for-code-point)
    #   6. other scalars (bool, ...) -> equality by value
    def value_equal?(old, new)
      old_nil = old.nil?
      new_nil = new.nil?
      return true if old_nil && new_nil
      return false if old_nil != new_nil

      old_dec = to_big_decimal(old)
      new_dec = to_big_decimal(new)
      if old_dec && new_dec
        # Both numeric -> compare by value (scale/trailing-zeros irrelevant).
        return old_dec == new_dec
      end
      # Exactly one side numeric -> never equal (§6 rule 4); never coerce across
      # the numeric/string boundary.
      return false if old_dec.nil? != new_dec.nil?

      # Neither side is numeric.
      if old.is_a?(String) && new.is_a?(String)
        return old == new
      end

      old == new
    end

    # to_big_decimal canonicalizes a numeric-bearing value to BigDecimal, or
    # returns nil when the value is not numeric.
    #
    # The numeric/string asymmetry of format.md §6: a DB driver's textual decimal
    # (e.g. pg/sqlite returning "1300.00" for a DECIMAL column) is a numeric value
    # in string clothing and IS coerced. A YAML-side String, however, is decided by
    # the caller via value_equal?: when BOTH sides are Strings, value_equal? takes
    # the exact-string path (rule 5) before this method's numeric coercion can make
    # two numeric-looking strings compare equal. A numeric-looking String only
    # reaches the BigDecimal path here when the OTHER side is a genuine numeric
    # (Integer/Float/BigDecimal) — i.e. a stored decimal returned as text vs a YAML
    # number — which is exactly the §6 rule-3 "both numeric" case.
    def to_big_decimal(value)
      case value
      when Integer
        BigDecimal(value.to_s)
      when BigDecimal
        value
      when Float
        # Float#to_s yields the shortest round-trip decimal ("1300.0", "0.1"),
        # giving the human-meant value. BigDecimal(float) WITHOUT .to_s would expose
        # the binary-float artifact and produce wrong inequalities (Risks).
        BigDecimal(value.to_s)
      when Rational
        value.to_d(0)
      when String
        numeric_string_to_big_decimal(value)
      else
        nil
      end
    end

    # numeric_string_to_big_decimal parses a String to BigDecimal iff it is a
    # well-formed numeric literal, else nil. BigDecimal("alice") would raise; an
    # empty or non-numeric string must simply be "not numeric".
    def numeric_string_to_big_decimal(str)
      return nil if str.empty?

      BigDecimal(str)
    rescue ArgumentError, TypeError
      nil
    end
  end
end
