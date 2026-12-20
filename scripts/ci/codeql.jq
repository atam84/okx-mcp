# Check reported results, not all rules in the query pack.
[.[].runs[]] as $runs |
($runs | length > 0) and
all($runs[];
  ([.tool.driver, .tool.extensions[]?] | map(.rules[]? |
    select(((.properties["security-severity"] // 0) | tonumber) >= 9) |
    .id)) as $critical |
  all(.results[]?; .ruleId as $rule | $critical | index($rule) == null)
)
